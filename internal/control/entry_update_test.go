package control_test

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/client"
)

// Keep a stream open through a real manual entry addition. No foreground
// call, new stream or adapter health check drives discovery of that edit.
func TestConnectedNetworkWatch(t *testing.T) {
	ctx := t.Context()
	f, hosts := routeFixture(t, "exit-1", "front-a", "front-b")
	_, err := f.db.Exec(ctx, `UPDATE machines SET info='{"ports":["udp/40501"]}' WHERE id='front-b'`)
	must(t, err)
	input := api.RouteInput{Key: "manual-entry-0001", Mode: "forward", Front: "front-a", Exit: "exit-1", Landing: "auto", Name: "常用线路", Rate: 10000, Plans: []string{"test"}}
	first := previewRoute(t, f, input)
	stage(t, f, first)
	activation(t, f, hosts, first)
	u := f.device(t)
	_, err = u.Login(ctx, mail, pass, "connected-watch")
	must(t, err)
	c := &client.Connection{API: u, Line: first.Line}
	defer c.Close()
	target, _ := echo(t)
	stream, err := c.Open(ctx, "tcp", target)
	must(t, err)
	defer stream.Close()
	c.StartRecovery()
	version := c.Version()
	start := time.Now()
	send := func() {
		t.Helper()
		must(t, stream.SetDeadline(time.Now().Add(5*time.Second)))
		_, e := stream.Write([]byte("ok"))
		must(t, e)
		b := make([]byte, 2)
		_, e = io.ReadFull(stream, b)
		must(t, e)
		expect(t, string(b) == "ok", "stream changed across update")
		must(t, stream.SetDeadline(time.Time{}))
	}
	send()
	input.Key, input.Revision, input.Line = "manual-entry-0002", 1, first.Line
	input.Front, input.FrontStrategy = "", "failover"
	input.Fronts = []api.FrontMember{{Machine: "front-a", Weight: 1}, {Machine: "front-b", Weight: 1}}
	second := previewRoute(t, f, input)
	expect(t, second.EntryUpdate == first.Input.Key && second.Nodes[0].ID == first.Nodes[0].ID && second.Nodes[2].ID == first.Nodes[1].ID, "did not retain live services: %+v", second)
	stage(t, f, second)
	activation(t, f, hosts, second)
	fresh, err := u.Network(ctx)
	must(t, err)
	expect(t, version != fresh.Version && fresh.Lines[0].Entrances != nil, "missing new version")
	nextHeartbeat := start.Add(10 * time.Second)
	for c.Version() != fresh.Version && time.Since(start) < 37*time.Second {
		time.Sleep(250 * time.Millisecond)
		if !time.Now().Before(nextHeartbeat) {
			for _, host := range hosts {
				must(t, host.Sync(ctx))
			}
			nextHeartbeat = time.Now().Add(10 * time.Second)
		}
	}
	expect(t, c.Version() == fresh.Version && !c.Recovering(), "background sync missed version")
	t.Log("idle device observed new entry after", time.Since(start))
	var live, all int
	must(t, f.db.QueryRow(ctx, "SELECT count(*) FILTER(WHERE expires>extract(epoch FROM now())),count(*) FROM grants WHERE line_id=$1", first.Line).Scan(&live, &all))
	expect(t, live == 1 && all == 1, "healthy session lost %d/%d", live, all)
	send()
	input.Key, input.Revision = "manual-entry-0003", 2
	input.Fronts = input.Fronts[1:]
	last := previewRoute(t, f, input)
	expect(t, last.EntryUpdate == second.Input.Key && last.Nodes[0].ID == second.Nodes[1].ID, "standby changed")
	stage(t, f, last)
	activation(t, f, hosts, last)
	must(t, c.PollNetwork(ctx, true))
	eventually(t, 4*time.Second, func() bool { return !c.Recovering() })
	l, err := c.Health(ctx)
	must(t, err)
	expect(t, l.ID == first.Line && l.Address == second.Nodes[1].Address, "did not reselect after withdrawal")
	_, err = f.db.Exec(ctx, "UPDATE sessions SET revoked=true")
	must(t, err)
	err = c.PollNetwork(ctx, true)
	expect(t, errors.Is(err, api.Error{Code: "unauthorized"}) && c.Stats().Connections == 0 && !c.Recovering(), "device revocation ignored %v", err)
}

type watchTransport struct {
	base  http.RoundTripper
	wait  chan struct{}
	count atomic.Int32
}

func (w *watchTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Header.Get("If-None-Match") != "" {
		if w.count.Add(1) == 1 {
			close(w.wait)
		}
		<-r.Context().Done()
		return nil, r.Context().Err()
	}
	return w.base.RoundTrip(r)
}

func TestNetworkPollCancellation(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t, time.Minute)
	target, _ := echo(t)
	roots := f.node(t, target)
	u := f.device(t)
	_, err := u.Login(ctx, mail, pass, "cancel-watch")
	must(t, err)
	w := &watchTransport{base: u.HTTP.Transport, wait: make(chan struct{})}
	u.HTTP = &http.Client{Transport: w}
	c := &client.Connection{API: u, Roots: roots}
	defer c.Close()
	_, err = c.Connect(ctx)
	must(t, err)
	c.StartRecovery()
	must(t, c.PollNetwork(ctx, false))
	expect(t, w.count.Load() == 0, "unnecessary check")
	done := make(chan error, 2)
	go func() { done <- c.PollNetwork(ctx, true) }()
	select {
	case <-w.wait:
	case <-time.After(2 * time.Second):
		t.Fatal("no conditional read")
	}
	short, cancel := context.WithTimeout(ctx, 80*time.Millisecond)
	defer cancel()
	err = c.PollNetwork(short, true)
	expect(t, errors.Is(err, context.DeadlineExceeded) && w.count.Load() == 1, "poll was duplicated or did not honor its own deadline")
	start := time.Now()
	c.Close()
	expect(t, <-done != nil && time.Since(start) < time.Second, "disconnect did not cancel poll")
}

func TestStandbyDiagnosis(t *testing.T) {
	ctx := t.Context()
	f, hosts := routeFixture(t, "exit-a", "exit-b")
	_, err := f.db.Exec(ctx, `UPDATE machines SET info='{"ports":["udp/30501"]}' WHERE id='exit-b'`)
	must(t, err)
	p := previewRoute(t, f, api.RouteInput{Key: "standby-diagnose-0001", Name: "备用路径", Mode: "direct", ExitMembers: []api.FrontMember{{Machine: "exit-a", Weight: 1}, {Machine: "exit-b", Weight: 1}}, ExitStrategy: "failover", Rate: 10000, Plans: []string{"test"}})
	stage(t, f, p)
	syncPaths(t, f, hosts, p)
	must(t, f.svc.ReconcileRoutes(ctx))
	assertJob(t, f, p.Input.Key, "active")
	path := "/v1/admin/routes/" + p.Input.Key + "/diagnose"
	var r api.RouteReport
	must(t, f.admin.Do(ctx, "POST", path, map[string]int{"rank": 1}, &r))
	expect(t, r.Standby && r.Available && r.Hops[0].Agent == p.Alternates[0].Nodes[0].ID && len(r.Entrances) == 1 && r.Entrances[0].Checks[3].State == "ok", "unexpected report %+v", r)
	for _, input := range []any{map[string]int{"rank": 2}, map[string]int{"rank": -1}, map[string]string{"address": "untrusted.invalid"}} {
		expect(t, f.admin.Do(ctx, "POST", path, input, nil) != nil, "unbound target accepted")
	}
	var n int
	must(t, f.db.QueryRow(ctx, "SELECT count(*) FROM grants WHERE line_id=$1", p.Line).Scan(&n))
	expect(t, n == 0 && currentPath(t, f, p.Line, "active").Rank == 0, "diagnostic changed traffic")
}

// Add a second entry after an operator has promoted the second landing.
// Both the manual edit and the next group sync must keep this choice,
// the socket identities on both paths and a functioning path back.
func TestManualMultiPathUpdate(t *testing.T) {
	ctx := t.Context()
	f, hosts := routeFixture(t, "exit-a", "exit-b", "front-a", "front-b")
	_, err := f.db.Exec(ctx, `UPDATE machines SET info='{"ports":["udp/40501","udp/40502"]}' WHERE id='front-b'`)
	must(t, err)
	entries := savePool(t, f, api.FrontPool{Name: "可选入口", Strategy: "failover", Members: []api.FrontMember{{Machine: "front-a", Weight: 1}, {Machine: "front-b", Weight: 1}}})
	in := api.RouteInput{Key: "manual-matrix-001", Name: "跨路径编辑", Mode: "forward", Front: "front-a", ExitMembers: []api.FrontMember{{Machine: "exit-a", Weight: 1}, {Machine: "exit-b", Weight: 1}}, ExitStrategy: "failover", ExitPort: 30955, Rate: 10000, Plans: []string{"test"}}
	deploy := func(p api.RoutePlan) {
		t.Helper()
		stage(t, f, p)
		syncPaths(t, f, hosts, p)
		must(t, f.svc.ReconcileRoutes(ctx))
		assertJob(t, f, p.Input.Key, "active")
	}
	first := previewRoute(t, f, in)
	deploy(first)
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/routes/"+first.Input.Key+"/switch", api.RouteSwitch{Revision: 1, Rank: 1}, nil))
	in.Key, in.Line, in.Revision, in.Front, in.Pool = "manual-matrix-002", first.Line, 2, "", entries.ID
	edit := previewRoute(t, f, in)
	expect(t, edit.EntryUpdate == first.Input.Key && edit.Rank == 1 && len(edit.Alternates) == 1, "lost promoted path on entry edit")
	active, backup := edit.Nodes, edit.Alternates[0].Nodes
	expect(t, len(active) == 3 && len(backup) == 3 && active[0].ID == first.Alternates[0].Nodes[0].ID && active[2].ID == first.Alternates[0].Nodes[1].ID && backup[0].ID == first.Nodes[0].ID && backup[2].ID == first.Nodes[1].ID, "listener identity changed")
	expect(t, active[1].ID != backup[1].ID && active[1].Port != backup[1].Port, "standby listener collision")
	deploy(edit)
	user := f.device(t)
	_, err = user.Login(ctx, mail, pass, "matrix")
	must(t, err)
	echoLine(t, user, first.Line)
	entries.Members = entries.Members[1:]
	savePool(t, f, entries)
	must(t, f.svc.ReconcileRoutes(ctx))
	now := currentPath(t, f, first.Line, "active")
	expect(t, now.Rank == 1 && now.SyncOf == edit.Input.Key && len(now.Nodes) == 2 && now.Nodes[0].ID == active[1].ID && now.Alternates[0].Nodes[0].ID == backup[1].ID, "group sync lost primary or standby")
	echoLine(t, user, first.Line)
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/routes/"+now.Input.Key+"/switch", api.RouteSwitch{Revision: 4, Rank: 0}, nil))
	for _, h := range hosts {
		must(t, h.Sync(ctx))
	}
	now = currentPath(t, f, first.Line, "active")
	expect(t, now.Rank == 0 && now.Nodes[1].ID == first.Nodes[1].ID && now.Nodes[0].ID == backup[1].ID, "did not return to original landing")
	echoLine(t, user, first.Line)
}

func TestNetworkEntitlementRevocation(t *testing.T) {
	for _, reason := range []string{"expired", "quota_exhausted"} {
		t.Run(reason, func(t *testing.T) {
			ctx := t.Context()
			f := newFixture(t, time.Minute)
			target, _ := echo(t)
			roots := f.node(t, target)
			u := f.device(t)
			_, err := u.Login(ctx, mail, pass, "quota-watch")
			must(t, err)
			c := &client.Connection{API: u, Roots: roots, Line: f.line.ID}
			defer c.Close()
			stream, err := c.Open(ctx, "tcp", target)
			must(t, err)
			defer stream.Close()
			c.StartRecovery()
			must(t, stream.SetDeadline(time.Now().Add(4*time.Second)))
			_, err = stream.Write([]byte("ok"))
			must(t, err)
			var echoed [2]byte
			_, err = io.ReadFull(stream, echoed[:])
			must(t, err)
			expected := api.Error{Code: reason}
			if reason == "expired" {
				changed, err := f.db.Exec(ctx, "UPDATE accounts SET expires=1 WHERE email=$1", mail)
				must(t, err)
				expect(t, changed.RowsAffected() == 1, "did not expire fixture account")
				// The exit polls every 90 ms and may close the connection before
				// the conditional request. In that case recovery gets the denial.
				err = c.PollNetwork(ctx, true)
				expect(t, err == nil || errors.Is(err, expected), "poll error %v", err)
			} else {
				// A foreground snapshot can arrive before the exit learns of
				// the quota change. It must terminate the active stream itself.
				c.ObserveNetwork(api.Network{Version: "quota-change", Lines: []api.Line{}, Unavailable: reason})
			}
			eventually(t, 2*time.Second, func() bool {
				_, err = c.Health(ctx)
				return errors.Is(err, expected) && !c.Recovering() && c.Stats().Connections == 0
			})
			_, err = stream.Write([]byte("no"))
			if err == nil {
				_, err = io.ReadFull(stream, echoed[:])
			}
			var ne net.Error
			expect(t, err != nil && !(errors.As(err, &ne) && ne.Timeout()), "open stream remained usable after entitlement expired")
		})
	}
}
