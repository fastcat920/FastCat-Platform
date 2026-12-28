package client

import (
	"crypto/ed25519"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/network/split"
)

func ruleSample(t *testing.T, key ed25519.PrivateKey, revision int64, host string, objects map[string][]byte) api.RuleManifest {
	t.Helper()
	m := api.RuleManifest{Format: 1, Revision: revision}
	for i, row := range []string{host, "2.2.2.0/24", "2001:db8::/32"} {
		b, e := split.Pack([]string{row})
		if e != nil {
			t.Fatal(e)
		}
		digest := api.Hash(b)
		objects[digest] = b
		m.Files[i] = api.RuleFile{Size: len(b), Count: 1, Digest: digest}
	}
	m.Sign(key)
	return m
}

func TestRuleCacheRetryAndReuse(t *testing.T) {
	_, key, _ := ed25519.GenerateKey(nil)
	objects := map[string][]byte{}
	old := ruleSample(t, key, 1, "one.test", objects)
	next := ruleSample(t, key, 2, "two.test", objects)
	var calls atomic.Int64
	var broken atomic.Bool
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if q.URL.Path == "/v1/client/network" {
			w.Header().Set("ETag", q.Header.Get("If-None-Match"))
			w.WriteHeader(304)
			return
		}
		calls.Add(1)
		b := objects[strings.TrimPrefix(q.URL.Path, "/v1/client/rules/")]
		if broken.Load() {
			b = b[:len(b)/2]
		}
		w.Write(b)
	}))
	defer ts.Close()
	dir := t.TempDir()
	r := NewRuleCache(dir, "realm")
	defer r.Close()
	c := Client{Base: ts.URL, Rules: r}
	r.Poll(c, &old, true)
	r.wg.Wait()
	initial := r.Library()
	if initial == nil || calls.Load() != 3 {
		t.Fatal(r.Status(), calls.Load())
	}
	broken.Store(true)
	r.Poll(c, &next, true)
	r.wg.Wait()
	if calls.Load() != 4 || r.Library() != initial || r.Status().State != "retry" || time.Until(r.retry) < 4*time.Minute {
		t.Fatal("partial download replaced good index", r.Status())
	}
	broken.Store(false)
	check := func() {
		_, changed, e := c.NetworkIfChanged(t.Context(), strings.Repeat("1", 64))
		if changed || e != nil {
			t.Fatal(changed, e)
		}
		r.wg.Wait()
	}
	check()
	if calls.Load() != 4 {
		t.Fatal("ignored backoff")
	}
	r.retry = time.Now().Add(-time.Second)
	check()
	if r.Status().Revision != 2 || calls.Load() != 5 || !split.NewWithLibrary(split.Config{}, r.Library()).Direct("a.two.test") {
		t.Fatal("304 failed to recover", r.Status())
	}
	r.Poll(c, &old, true)
	_, untrusted, _ := ed25519.GenerateKey(nil)
	invalid := ruleSample(t, untrusted, 3, "three.test", objects)
	r.Poll(c, &invalid, true)
	r.wg.Wait()
	if r.Status().Revision != 2 || calls.Load() != 5 {
		t.Fatal("rollback or key substitution")
	}
	if e := os.WriteFile(filepath.Join(r.dir, next.Files[0].Digest), []byte("corrupt"), 0600); e != nil {
		t.Fatal(e)
	}
	other := NewRuleCache(dir, "realm")
	defer other.Close()
	if other.Status().Revision != 1 {
		t.Fatal("previous snapshot missing")
	}
	other.Poll(c, &next, true)
	other.wg.Wait()
	if other.Status().Revision != 2 || calls.Load() != 6 {
		t.Fatal("repair", other.Status())
	}
}

func TestRuleCacheConcurrent(t *testing.T) {
	_, key, _ := ed25519.GenerateKey(nil)
	objects := map[string][]byte{}
	first := ruleSample(t, key, 1, "first.test", objects)
	second := ruleSample(t, key, 2, "second.test", objects)
	var calls atomic.Int64
	started, release := make(chan struct{}), make(chan struct{})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if calls.Add(1) == 1 {
			close(started)
			select {
			case <-release:
			case <-q.Context().Done():
				return
			}
		}
		w.Write(objects[strings.TrimPrefix(q.URL.Path, "/v1/client/rules/")])
	}))
	defer ts.Close()
	dir := t.TempDir()
	a, b := NewRuleCache(dir, "shared"), NewRuleCache(dir, "shared")
	defer a.Close()
	defer b.Close()
	c := Client{Base: ts.URL}
	a.Poll(c, &first, true)
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("download not started")
	}
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() { a.Poll(c, &second, true); b.Poll(c, &second, true); _ = a.Status(); _ = b.Library() })
	}
	wg.Wait()
	close(release)
	a.wg.Wait()
	b.wg.Wait()
	if calls.Load() != 4 || a.Status().Revision != 2 || b.Status().Revision != 2 {
		t.Fatal(calls.Load(), a.Status(), b.Status())
	}
	a.Close()
	a.Poll(c, &second, true)
	if a.busy {
		t.Fatal("update after close")
	}
}

func TestRuleCacheCloseDuringDownload(t *testing.T) {
	_, key, _ := ed25519.GenerateKey(nil)
	m := ruleSample(t, key, 1, "one.test", map[string][]byte{})
	started := make(chan struct{})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		close(started)
		<-q.Context().Done()
	}))
	defer ts.Close()
	r := NewRuleCache(t.TempDir(), "test")
	r.Poll(Client{Base: ts.URL}, &m, true)
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		r.Close()
		t.Fatal("no pending request")
	}
	r.Close()
	if r.Library() != nil || r.busy {
		t.Fatal("partial snapshot committed")
	}
}
