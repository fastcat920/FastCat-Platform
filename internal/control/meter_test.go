package control_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/network/exit"
)

type loseReceipt struct{ real http.RoundTripper }

func (l loseReceipt) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, e := l.real.RoundTrip(r)
	if e != nil {
		return nil, e
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	return nil, io.ErrUnexpectedEOF
}

func TestSpoolAndPeriod(t *testing.T) {
	f := newFixture(t, time.Minute)
	f.publish(t, "127.0.0.1:1234")
	ctx := t.Context()
	c := f.device(t)
	_, e := c.Login(ctx, mail, pass, "spool")
	must(t, e)
	g, e := c.Grant(ctx, "direct")
	must(t, e)
	root := t.TempDir()
	lost := f.remote
	lost.HTTP = &http.Client{Transport: loseReceipt{lost.HTTP.Transport}}
	l := &exit.Ledger{Dir: root, Remote: lost}
	must(t, l.Record(g.ID, 100, 200))
	expect(t, l.Flush(ctx) != nil, "expected interrupted response")
	read := func() int64 {
		var profile api.Account
		must(t, c.Do(ctx, "GET", "/v1/account", nil, &profile))
		return profile.Used
	}
	expect(t, read() == 300, "first request did not commit")
	entries, e := os.ReadDir(root)
	must(t, e)
	expect(t, len(entries) == 1, "unconfirmed batch not kept")
	// Recreate the process with the same spool. The server must not bill twice.
	l = &exit.Ledger{Dir: root, Remote: f.remote}
	must(t, l.Flush(ctx))
	expect(t, read() == 300, "retry was billed twice")
	must(t, l.Record(g.ID, 20, 30))
	_, e = f.db.Exec(ctx, "UPDATE accounts SET period=period+1,used=0")
	must(t, e)
	must(t, l.Flush(ctx))
	expect(t, read() == 0, "old cycle charged to new quota")
	var snap api.Snapshot
	must(t, f.remote.Do(ctx, "GET", "/v1/agent/state", nil, &snap))
	expect(t, len(snap.Active) == 0, "old period grant valid")
	next, e := c.Grant(ctx, "direct")
	must(t, e)
	must(t, l.Record(next.ID, 37, 16))
	must(t, os.WriteFile(filepath.Join(root, "0000.json"), []byte("{"), 0600))
	expect(t, l.Flush(ctx) != nil, "lost corrupt batch warning")
	expect(t, read() == 53, "corrupt batch blocked valid reports")
	var count, total int64
	must(t, f.db.QueryRow(ctx, "SELECT count(*),sum(up+down) FROM usage_batches").Scan(&count, &total))
	expect(t, count == 3 && total == 403, "audit data %d %d", count, total)
	t.Log("replayed receipts and late usage", total, "current", read())
}
func TestQuotaAndRevocation(t *testing.T) {
	f := newFixture(t, time.Minute)
	f.publish(t, "127.0.0.1:1234")
	ctx := t.Context()
	c := f.device(t)
	_, e := c.Login(ctx, mail, pass, "quota")
	must(t, e)
	g, e := c.Grant(ctx, "direct")
	must(t, e)
	wrong := f.remote
	wrong.Agent = "other"
	receipt := api.Usage{ID: "bytes", Grant: g.ID, Up: 1 << 30}
	expect(t, wrong.Do(ctx, "POST", "/v1/agent/usage", receipt, nil) != nil, "foreign agent")
	must(t, f.remote.Do(ctx, "POST", "/v1/agent/usage", receipt, nil))
	_, e = c.Grant(ctx, "direct")
	expect(t, errors.Is(e, api.Error{Code: "no_access"}), "quota allowed %v", e)
	var nw api.Network
	must(t, c.Do(ctx, "GET", "/v1/client/network", nil, &nw))
	expect(t, len(nw.Lines) == 0, "quota line exposed")
	var snap api.Snapshot
	must(t, f.remote.Do(ctx, "GET", "/v1/agent/state", nil, &snap))
	expect(t, len(snap.Active) == 0, "quota grant active")
}
func TestProofBindsBodyAndPath(t *testing.T) {
	f := newFixture(t, time.Minute)
	c := f.device(t)
	_, e := c.Login(t.Context(), mail, pass, "proof")
	must(t, e)
	for _, change := range []func(*http.Request){
		func(r *http.Request) { r.URL.Path = "/v1/devices" },
		func(r *http.Request) { r.Header.Del("X-FCP-Nonce") },
		func(r *http.Request) { r.Header.Set("X-FCP-Proof", "aA") },
		func(r *http.Request) { r.Body = http.NoBody; r.ContentLength = 0 },
	} {
		r, e := c.Request(t.Context(), "GET", "/v1/account", api.Result{OK: true})
		must(t, e)
		change(r)
		resp, e := c.HTTP.Do(r)
		must(t, e)
		resp.Body.Close()
		expect(t, resp.StatusCode == 401, "changed proof accepted %d", resp.StatusCode)
	}
	cancelCtx, stop := context.WithCancel(t.Context())
	stop()
	expect(t, c.Do(cancelCtx, "GET", "/v1/account", nil, nil) != nil, "cancelled request sent")
}

func TestAtomicUsageBatch(t *testing.T) {
	f := newFixture(t, time.Minute)
	f.publish(t, "127.0.0.1:1234")
	ctx := t.Context()
	c := f.device(t)
	_, err := c.Login(ctx, mail, pass, "batch")
	must(t, err)
	g, err := c.Grant(ctx, "direct")
	must(t, err)
	batch := []api.Usage{{ID: "a1", Grant: g.ID, Up: 22}, {ID: "a2", Grant: g.ID, Down: 33}}
	post := func() error { return f.remote.Do(ctx, "POST", "/v1/agent/usage", batch, nil) }
	must(t, post())
	must(t, post())
	batch[0].ID = "a3"
	batch[1].Down++
	expect(t, errors.Is(post(), api.Error{Code: "conflict"}), "no conflict")
	var profile api.Account
	must(t, c.Do(ctx, "GET", "/v1/account", nil, &profile))
	expect(t, profile.Used == 55, "batch replay or rollback incorrect")
}
