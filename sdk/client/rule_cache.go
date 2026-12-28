package client

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/membudget"
	"fastcat.local/platform/network/split"
)

func (r *RuleCache) ForceNext() { r.force.Store(true) }

// RuleCache serializes network updates outside the connection and engine locks.
// The server key is pinned on the first authenticated network response per realm.
type RuleCache struct {
	force    atomic.Bool
	dir      string
	mu       sync.Mutex
	active   atomic.Pointer[split.Library]
	current  api.RuleManifest
	pending  *api.RuleManifest
	key      []byte
	busy     bool
	closed   bool
	updated  int64
	failures int
	retry    time.Time
	cancel   context.CancelFunc
	wg       sync.WaitGroup
}
type RuleStatus struct {
	Revision int64  `json:"revision"`
	Updated  int64  `json:"updated"`
	Target   int64  `json:"target"`
	State    string `json:"state"`
}

func (r *RuleCache) Status() RuleStatus {
	if r == nil {
		return RuleStatus{State: "builtin"}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	v := RuleStatus{Revision: r.current.Revision, Updated: r.updated, State: "builtin"}
	if v.Revision > 0 {
		v.State = "ready"
	}
	if r.pending != nil {
		v.Target = r.pending.Revision
	}
	if r.busy {
		v.State = "updating"
	} else if r.failures > 0 {
		v.State = "retry"
	}
	return v
}
func (r *RuleCache) Library() *split.Library {
	if r == nil {
		return nil
	}
	return r.active.Load()
}
func (r *RuleCache) Close() {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.closed = true
	if r.cancel != nil {
		r.cancel()
	}
	r.mu.Unlock()
	r.wg.Wait()
}

type diskRules struct {
	Current  api.RuleManifest
	Previous api.RuleManifest
	Updated  int64
}

func readBounded(path string, limit int) []byte {
	f, e := os.Open(path)
	if e != nil {
		return nil
	}
	defer f.Close()
	if limit < 0 || limit > split.MaxPacked {
		return nil
	}
	b := make([]byte, limit+1)
	n, e := io.ReadFull(f, b)
	if e != io.ErrUnexpectedEOF || n > limit {
		return nil
	}
	return b[:n]
}
func atomicWrite(dir, name string, b []byte) error {
	f, e := os.CreateTemp(dir, ".part-")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	_, e = f.Write(b)
	if e == nil {
		e = f.Sync()
	}
	if err := f.Close(); e == nil {
		e = err
	}
	if e != nil {
		return e
	}
	return os.Rename(f.Name(), filepath.Join(dir, name))
}
func (r *RuleCache) readState() (s diskRules) {
	if json.Unmarshal(readBounded(filepath.Join(r.dir, "state.json"), 16384), &s) != nil {
		return diskRules{}
	}
	return
}
func (r *RuleCache) load(m api.RuleManifest) (*split.Library, error) {
	if !m.Valid() {
		return nil, split.ErrRules
	}
	return split.LoadEach(func(i int) ([]byte, error) {
		f := m.Files[i]
		b := readBounded(filepath.Join(r.dir, f.Digest), f.Size)
		if len(b) != f.Size || api.Hash(b) != f.Digest {
			return nil, split.ErrRules
		}
		return b, nil
	})
}
func NewRuleCache(root, realm string) *RuleCache {
	if !filepath.IsAbs(root) {
		return nil
	}
	r := &RuleCache{dir: filepath.Join(root, api.Hash([]byte(realm)))}
	r.key = readBounded(filepath.Join(r.dir, "key"), 32)
	s := r.readState()
	for _, m := range []api.RuleManifest{s.Current, s.Previous} {
		if bytes.Equal(m.Key, r.key) {
			if l, err := r.load(m); err == nil {
				r.active.Store(l)
				r.current = m
				r.updated = s.Updated
				break
			}
		}
	}
	return r
}
func (r *RuleCache) validTarget(m *api.RuleManifest) bool {
	return m != nil && m.Valid() && (len(r.key) == 0 || bytes.Equal(r.key, m.Key))
}

// Poll receives a nil manifest on 304. Retry a pending download even if the node list is unchanged.
func (r *RuleCache) Poll(c Client, m *api.RuleManifest, force bool) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	if m != nil && m.Revision > r.current.Revision && (r.pending == nil || m.Revision >= r.pending.Revision) {
		if !r.validTarget(m) {
			r.failures++
			return
		}
		if r.pending == nil || m.Revision > r.pending.Revision {
			copy := *m
			copy.Key = bytes.Clone(m.Key)
			copy.Signature = bytes.Clone(m.Signature)
			r.pending = &copy
			r.retry = time.Time{}
			r.failures = 0
		}
	}
	force = r.force.Swap(false) || force
	if r.pending == nil || r.busy || !force && time.Now().Before(r.retry) {
		return
	}
	target := *r.pending
	delay := time.Duration(0)
	if !force && r.current.Revision != 0 && r.failures == 0 && c.Origins != nil {
		delay = time.Duration(rand.IntN(31)) * time.Second
	}
	// Bound deferral to avoid starving updates under sustained load.
	if !force && r.current.Revision != 0 && membudget.Pressure(2<<20) {
		delay = max(delay, 30*time.Second)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	r.cancel = cancel
	r.busy = true
	r.wg.Go(func() {
		defer cancel()
		select {
		case <-time.After(delay):
		case <-ctx.Done():
			r.mu.Lock()
			r.busy = false
			r.mu.Unlock()
			return
		}
		l, stamp, err := r.install(ctx, c, target)
		r.mu.Lock()
		r.busy = false
		if err == nil {
			r.current = target
			r.key = target.Key
			r.updated = stamp
			r.active.Store(l)
			if r.pending.Revision <= target.Revision {
				r.pending = nil
			}
			r.failures = 0
			r.retry = time.Time{}
		} else if r.pending.Revision == target.Revision {
			delays := []time.Duration{5 * time.Minute, 30 * time.Minute, 2 * time.Hour, 6 * time.Hour}
			d := delays[min(r.failures, len(delays)-1)]
			r.retry = time.Now().Add(d + time.Duration(rand.IntN(60))*time.Second)
			r.failures++
		}
		next := r.pending != nil && r.pending.Revision > target.Revision
		r.mu.Unlock()
		if next {
			r.Poll(c, nil, false)
		}
	})
}
func (r *RuleCache) install(ctx context.Context, c Client, m api.RuleManifest) (*split.Library, int64, error) {
	if e := os.MkdirAll(r.dir, 0700); e != nil {
		return nil, 0, e
	}
	lock, e := os.OpenFile(filepath.Join(r.dir, "sync.lock"), os.O_RDWR|os.O_CREATE, 0600)
	if e != nil {
		return nil, 0, e
	}
	defer lock.Close()
	for !tryRuleLock(lock) {
		select {
		case <-ctx.Done():
			return nil, 0, ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
	pin := readBounded(filepath.Join(r.dir, "key"), 32)
	if len(pin) > 0 && !bytes.Equal(pin, m.Key) {
		return nil, 0, split.ErrRules
	}
	s := r.readState()
	if s.Current.Valid() && bytes.Equal(s.Current.Key, m.Key) && s.Current.Revision > m.Revision {
		return nil, 0, split.ErrRules
	}
	if s.Current.Revision == m.Revision && bytes.Equal(s.Current.Signature, m.Signature) {
		if l, e := r.load(s.Current); e == nil {
			return l, s.Updated, nil
		}
	}
	for _, f := range m.Files {
		if api.Hash(readBounded(filepath.Join(r.dir, f.Digest), f.Size)) == f.Digest {
			continue
		}
		var body ruleBytes
		body.limit = f.Size
		if e = c.Do(ctx, "GET", "/v1/client/rules/"+f.Digest, nil, &body); e != nil {
			return nil, 0, e
		}
		if len(body.b) != f.Size || api.Hash(body.b) != f.Digest {
			return nil, 0, split.ErrRules
		}
		if e = atomicWrite(r.dir, f.Digest, body.b); e != nil {
			return nil, 0, e
		}
	}
	lib, e := r.load(m)
	if e != nil {
		return nil, 0, e
	}
	if len(pin) == 0 {
		if e = atomicWrite(r.dir, "key", m.Key); e != nil {
			return nil, 0, e
		}
	}
	if s.Current.Revision != m.Revision && s.Current.Valid() && bytes.Equal(s.Current.Key, m.Key) {
		if r.current.Revision == s.Current.Revision && bytes.Equal(r.current.Signature, s.Current.Signature) {
			s.Previous = s.Current
		} else if _, e = r.load(s.Current); e == nil {
			s.Previous = s.Current
		}
	}
	s.Current = m
	s.Updated = time.Now().Unix()
	raw, _ := json.Marshal(s)
	if e = ctx.Err(); e != nil {
		return nil, 0, e
	}
	if e = atomicWrite(r.dir, "state.json", raw); e != nil {
		return nil, 0, e
	}
	r.clean(s)
	return lib, s.Updated, nil
}
func (r *RuleCache) clean(s diskRules) {
	keep := map[string]bool{"key": true, "sync.lock": true, "state.json": true}
	for _, m := range []api.RuleManifest{s.Current, s.Previous} {
		for _, f := range m.Files {
			keep[f.Digest] = true
		}
	}
	items, _ := os.ReadDir(r.dir)
	for _, item := range items {
		if !keep[item.Name()] && item.Type().IsRegular() && (len(item.Name()) == 64 || strings.HasPrefix(item.Name(), ".part-")) {
			_ = os.Remove(filepath.Join(r.dir, item.Name()))
		}
	}
}

type ruleBytes struct {
	b     []byte
	limit int
}
