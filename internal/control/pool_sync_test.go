package control_test

import (
	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/client"
	"testing"
	"time"
)

func TestPoolIncrementalSync(t *testing.T) {
	ctx := t.Context()
	f, hosts := routeFixture(t, "exit-1", "front-a", "relay-1", "front-b")
	_, err := f.db.Exec(ctx, `UPDATE machines SET info='{"ports":["udp/40501"]}' WHERE id='front-b'`)
	must(t, err)
	m1 := api.FrontMember{Machine: "front-a", Weight: 1}
	m2 := api.FrontMember{Machine: "front-b", Weight: 2}
	pool := savePool(t, f, api.FrontPool{Name: "同期更新", Strategy: "failover", Members: []api.FrontMember{m1}})
	p := previewRoute(t, f, api.RouteInput{Key: "sync-tunnel-000001", Mode: "tunnel", Name: "保留落地", Pool: pool.ID, Relay: "relay-1", Exit: "exit-1", ExitPort: 30701, RelayPort: 35701, Rate: 10000, Plans: []string{"test"}})
	stage(t, f, p)
	activation(t, f, hosts, p)
	op, _ := f.staffAccount(t, "syncops", "ops")
	user := f.device(t)
	_, err = user.Login(ctx, mail, pass, "entry")
	must(t, err)
	nw, err := user.Network(ctx)
	must(t, err)
	var original api.Line
	for _, l := range nw.Lines {
		if l.ID == p.Line {
			original = l
		}
	}
	roots, err := client.Trust(nw.Trust).Pool()
	must(t, err)
	active, err := user.Connect(ctx, original, roots)
	must(t, err)
	defer active.CloseWithError(0, "end")
	target, _ := echo(t)
	roundtrip(t, active, target, false)
	status := func() []api.PoolSync {
		var v []api.PoolSync
		must(t, op.Do(ctx, "GET", "/v1/admin/front-pools/sync", nil, &v))
		return v
	}
	current := func(state string) api.RoutePlan {
		var plan api.RoutePlan
		must(t, f.db.QueryRow(ctx, "SELECT plan FROM route_jobs WHERE line_id=$1 AND state=$2", p.Line, state).Scan(&plan))
		return plan
	}
	pool.Name = "改名"
	pool = savePool(t, f, pool)
	expect(t, len(status()) == 0, "rename alone restaged a route")
	// A separate draft should preserve the live policy and listeners.
	pool.Members = append(pool.Members, m2)
	var saved api.FrontPool
	must(t, op.Do(ctx, "POST", "/v1/admin/front-pools/save", struct {
		api.FrontPool
		Sync bool `json:"sync_routes"`
	}{pool, false}, &saved))
	pool = saved
	must(t, f.svc.ReconcileRoutes(ctx))
	expect(t, len(status()) == 0 && current("active").Input.Key == p.Input.Key, "opt out ignored")
	syncPath := "/v1/admin/front-pools/" + pool.ID + "/sync"
	expect(t, op.Do(ctx, "POST", syncPath, api.TemplateDelete{Version: pool.Version - 1}, nil) != nil, "stale pool accepted")
	retry := func() { must(t, op.Do(ctx, "POST", syncPath, api.TemplateDelete{Version: pool.Version}, nil)) }
	retry()
	expect(t, len(status()) == 1 && status()[0].State == "queued", "no durable queue")
	must(t, f.svc.ReconcileRoutes(ctx))
	pending := current("pending")
	expect(t, len(pending.Nodes) == 5 && pending.SyncOf == p.Input.Key && pending.Nodes[0].ID == p.Nodes[0].ID && pending.Nodes[1].ID == p.Nodes[1].ID && pending.Nodes[4].ID == p.Nodes[2].ID, "did not reuse services")
	expect(t, status()[0].State == "deploying" && current("active").Input.Key == p.Input.Key, "exposed candidate")
	roundtrip(t, active, target, false)
	// Failed service activation never retires an existing branch.
	_, err = f.db.Exec(ctx, "UPDATE agent_status SET reason='listen' WHERE agent_id=$1", pending.Nodes[2].ID)
	must(t, err)
	must(t, f.svc.ReconcileRoutes(ctx))
	assertJob(t, f, pending.Input.Key, "failed")
	expect(t, status()[0].State == "failed", "failed branch was retried")
	roundtrip(t, active, target, false)
	retry()
	must(t, f.svc.ReconcileRoutes(ctx))
	next := current("pending")
	activation(t, f, hosts, next)
	expect(t, len(status()) == 0 && current("active").PoolVersion == pool.Version, "sync never published")
	var live int
	must(t, f.db.QueryRow(ctx, "SELECT count(*) FROM grants WHERE line_id=$1 AND expires>$2", p.Line, time.Now().Unix()).Scan(&live))
	expect(t, live == 1, "live grants retired")
	roundtrip(t, active, target, false)
	nw2, err := user.Network(ctx)
	must(t, err)
	expect(t, nw.Version != nw2.Version, "new entrance did not change network version")
	for _, l := range nw2.Lines {
		if l.ID == p.Line {
			expect(t, l.Address == original.Address && l.Entrances != nil && l.Entrances.Fallback[0] == next.Nodes[2].Address, "wrong branch order")
		}
	}
	// Removal, reorder and strategy edits should not recreate listeners.
	pool.Strategy = "weighted"
	pool.Members = []api.FrontMember{m2, m1}
	pool = savePool(t, f, pool)
	must(t, f.svc.ReconcileRoutes(ctx))
	updated := current("active")
	expect(t, updated.Nodes[0].ID == next.Nodes[2].ID && updated.Nodes[1].ID == next.Nodes[3].ID && updated.Nodes[4].ID == p.Nodes[2].ID, "wrong reorder")
	roundtrip(t, active, target, false)
	pool.Members = []api.FrontMember{m1}
	pool = savePool(t, f, pool)
	must(t, f.svc.ReconcileRoutes(ctx))
	expect(t, len(current("active").Nodes) == 3, "member removal failed")
	roundtrip(t, active, target, false)
	pool.Members = []api.FrontMember{{Machine: "exit-1", Weight: 1}}
	pool = savePool(t, f, pool)
	must(t, f.svc.ReconcileRoutes(ctx))
	expect(t, len(status()) == 1 && status()[0].Reason == "route_cycle", "missing conflict")
	roundtrip(t, active, target, false)
}

// A second edit supersedes pending work on every line sharing a pool.
// A paused line stays on its old revision until re-enabled.
func TestPoolSharedRevision(t *testing.T) {
	ctx := t.Context()
	f, hosts := routeFixture(t, "exit-1", "front-a", "front-b")
	a := api.FrontMember{Machine: "front-a", Weight: 1}
	b := api.FrontMember{Machine: "front-b", Weight: 2}
	pool := savePool(t, f, api.FrontPool{Name: "shared", Strategy: "failover", Members: []api.FrontMember{a}})
	var originals []api.RoutePlan
	for i, name := range []string{"group-line-north", "group-line-south"} {
		p := previewRoute(t, f, api.RouteInput{Key: name, Name: name, Mode: "forward", Port: 41701 + i, ExitPort: 31701 + i, Pool: pool.ID, Exit: "exit-1", Rate: 10000, Plans: []string{"test"}})
		stage(t, f, p)
		activation(t, f, hosts, p)
		originals = append(originals, p)
	}
	state := func() map[string]string {
		var v []api.PoolSync
		must(t, f.admin.Do(ctx, "GET", "/v1/admin/front-pools/sync", nil, &v))
		result := map[string]string{}
		for _, s := range v {
			result[s.Line] = s.State
		}
		return result
	}
	pool.Members = append(pool.Members, b)
	pool = savePool(t, f, pool)
	must(t, f.svc.ReconcileRoutes(ctx))
	expect(t, len(state()) == 2, "did not schedule both routes")
	for _, p := range originals {
		expect(t, state()[p.Line] == "deploying", "not validating %s", p.Line)
	}
	// Before either new server is even started, withdraw the edit.
	pool.Members = []api.FrontMember{a}
	pool.Strategy = "weighted"
	pool = savePool(t, f, pool)
	must(t, f.svc.ReconcileRoutes(ctx))
	var superseded int
	must(t, f.db.QueryRow(ctx, "SELECT count(*) FROM route_jobs WHERE state='cancelled' AND reason='superseded'").Scan(&superseded))
	expect(t, superseded == 2, "superseded %d", superseded)
	paused := originals[1].Line
	enabled := func(on bool) {
		_, e := f.db.Exec(ctx, "UPDATE lines SET enabled=$1,revision=revision+1 WHERE id=$2", on, paused)
		must(t, e)
		must(t, f.svc.ReconcileRoutes(ctx))
	}
	enabled(false)
	expect(t, len(state()) == 1 && state()[paused] == "paused", "disabled route published: %v", state())
	enabled(true)
	expect(t, len(state()) == 0, "unfinished sync: %v", state())
	for _, p := range originals {
		var plan api.RoutePlan
		must(t, f.db.QueryRow(ctx, "SELECT plan FROM route_jobs WHERE line_id=$1 AND state='active'", p.Line).Scan(&plan))
		expect(t, plan.PoolVersion == pool.Version && plan.Strategy == "weighted" && len(plan.Nodes) == 2 && plan.Nodes[0].ID == p.Nodes[0].ID, "wrong generation for %s", p.Line)
	}
}
