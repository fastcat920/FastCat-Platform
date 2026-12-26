package exit

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/client"
)

type Ledger struct {
	Dir         string
	Remote      client.Client
	flush       sync.Mutex
	mu          sync.Mutex
	pending     map[usageKey]*commit
	legacyUntil time.Time
}
type usageKey struct{ grant, entry string }
type commit struct {
	up, down int64
	done     chan struct{}
	err      error
}

// Record before upload. Interrupted uploads reuse the same batch ID on retry.
func (l *Ledger) Record(grant string, up, down int64) error {
	return l.write(grant, "", up, down)
}

// Combine simultaneous stream checkpoints only within one authorization
// and entrance. Every caller waits for the durable receipt.
func (l *Ledger) record(grant, entrance string, up, down int64) error {
	if up < 0 || down < 0 || up > 1<<50 || down > 1<<50 || grant == "" {
		return errors.New("invalid usage counters")
	}
	key := usageKey{grant, entrance}
	l.mu.Lock()
	if l.pending == nil {
		l.pending = make(map[usageKey]*commit)
	}
	if p := l.pending[key]; p != nil {
		if p.up+up > 1<<50 || p.down+down > 1<<50 {
			l.mu.Unlock()
			return l.write(grant, entrance, up, down)
		}
		p.up += up
		p.down += down
		l.mu.Unlock()
		<-p.done
		return p.err
	}
	p := &commit{up: up, down: down, done: make(chan struct{})}
	l.pending[key] = p
	l.mu.Unlock()
	time.Sleep(2 * time.Millisecond)
	l.mu.Lock()
	delete(l.pending, key)
	l.mu.Unlock()
	p.err = l.write(grant, entrance, p.up, p.down)
	close(p.done)
	return p.err
}
func (l *Ledger) write(grant, entrance string, up, down int64) error {
	if up < 0 || down < 0 || up > 1<<50 || down > 1<<50 || grant == "" {
		return errors.New("invalid usage counters")
	}
	if up == 0 && down == 0 {
		return nil
	}
	if l.Dir == "" {
		return errors.New("meter spool directory missing")
	}
	if e := os.MkdirAll(l.Dir, 0700); e != nil {
		return e
	}
	var nonce [16]byte
	rand.Read(nonce[:])
	u := api.Usage{Entrance: entrance, ID: hex.EncodeToString(nonce[:]), Grant: grant, Up: up, Down: down}
	dst := filepath.Join(l.Dir, u.ID+".json")
	f, e := os.OpenFile(dst+".tmp", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	if e = json.NewEncoder(f).Encode(u); e == nil {
		e = f.Sync()
	}
	if err := f.Close(); e == nil {
		e = err
	}
	if e != nil {
		return e
	}
	if err := os.Rename(dst+".tmp", dst); err != nil {
		return err
	}
	dir, err := os.Open(l.Dir)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}
func (l *Ledger) Flush(ctx context.Context) error {
	return l.upload(ctx, nil)
}

// A probe exercises the same write, fsync, read and upload path. Its isolated
// spool is never picked up by the background subscriber usage worker.
func (l *Ledger) check(ctx context.Context, token []byte, id string, up, down int64) error {
	if l.Dir == "" {
		return errors.New("meter spool directory missing")
	}
	if err := os.MkdirAll(l.Dir, 0700); err != nil {
		return err
	}
	dir, err := os.MkdirTemp(l.Dir, ".check-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	trial := &Ledger{Dir: dir, Remote: l.Remote}
	if err = trial.Record(id, up, down); err != nil {
		return err
	}
	return trial.upload(ctx, token)
}

const ledgerPageSize = 256

func (l *Ledger) upload(ctx context.Context, permit []byte) error {
	l.flush.Lock()
	defer l.flush.Unlock()
	dir, e := os.Open(l.Dir)
	if permit != nil && e != nil {
		return errors.New("diagnostic usage batch missing")
	}
	if errors.Is(e, os.ErrNotExist) {
		return nil
	}
	if e != nil {
		return e
	}
	defer dir.Close()
	var damaged error
	batch := make([]api.Usage, 0, 64)
	// Reading in directory order bounds live entries irrespective of backlog.
	// Every flush starts at the beginning so concurrent renames not visible to
	// this directory cursor are picked up by a subsequent pass.
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		entries, err := dir.ReadDir(ledgerPageSize)
		if permit != nil && (err != nil || len(entries) != 1) {
			return errors.New("diagnostic usage batch missing")
		}
		if err != nil && err != io.EOF {
			return err
		}
		for _, f := range entries {
			if e := ctx.Err(); e != nil {
				return e
			}
			if !f.Type().IsRegular() || !strings.HasSuffix(f.Name(), ".json") {
				if permit != nil {
					return errors.New("diagnostic usage batch missing")
				}
				continue
			}
			file := filepath.Join(l.Dir, f.Name())
			data, e := os.ReadFile(file)
			if e != nil {
				return e
			}
			var u api.Usage
			if e = json.Unmarshal(data, &u); e != nil || f.Name() != u.ID+".json" {
				damaged = errors.New("invalid usage batch retained")
				continue
			}
			if permit == nil {
				batch = append(batch, u)
				if len(batch) == cap(batch) {
					if err := l.submit(ctx, batch); err != nil {
						return err
					}
					batch = batch[:0]
				}
				continue
			}
			var response api.Result
			path := "/v1/agent/diagnostic-usage"
			body := api.ProbeReceipt{Permit: permit, Usage: u}
			if e = l.Remote.Do(ctx, "POST", path, body, &response); e != nil {
				return e
			}
			if !response.OK {
				return errors.New("missing usage receipt")
			}
			if e = os.Remove(file); e != nil {
				return e
			}
		}
		if permit != nil || err == io.EOF {
			break
		}
	}
	if err := l.submit(ctx, batch); err != nil {
		return err
	}
	return damaged
}

// Batch acknowledgement is atomic. On an ambiguous response keep the
// original files and IDs so the panel can deduplicate the next attempt.
func (l *Ledger) submit(ctx context.Context, batch []api.Usage) error {
	if len(batch) == 0 {
		return nil
	}
	const path = "/v1/agent/usage"
	if len(batch) > 1 && time.Now().After(l.legacyUntil) {
		var ack api.Result
		err := l.Remote.Do(ctx, "POST", path, batch, &ack)
		if errors.Is(err, api.Error{Code: "invalid_input"}) {
			l.legacyUntil = time.Now().Add(5 * time.Minute)
		} else {
			if err != nil {
				return err
			}
			if !ack.OK {
				return errors.New("missing usage receipt")
			}
			for _, u := range batch {
				if err := os.Remove(filepath.Join(l.Dir, u.ID+".json")); err != nil {
					return err
				}
			}
			return nil
		}
	}
	for _, u := range batch {
		var ack api.Result
		if err := l.Remote.Do(ctx, "POST", path, u, &ack); err != nil {
			return err
		}
		if !ack.OK {
			return errors.New("missing usage receipt")
		}
		if err := os.Remove(filepath.Join(l.Dir, u.ID+".json")); err != nil {
			return err
		}
	}
	return nil
}
