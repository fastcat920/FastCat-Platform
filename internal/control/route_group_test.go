package control_test

import (
	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/client"
	"testing"
	"time"
)

func savePool(t *testing.T, f *fixture, in api.FrontPool) api.FrontPool {
	t.Helper()
	var result api.FrontPool
	must(t, f.admin.Do(t.Context(), "POST", "/v1/admin/front-pools/save", in, &result))
	return result
}
func TestManagedTunnelGroup(t *testing.T) {
	f, hosts := routeFixture(t, "exit-1", "front-a", "front-b", "relay-1")
	ctx := t.Context()
	// Both front agents share this OS. Reserve a distinct local listener for
	// the IPv6 member so dual stack binding is not platform-dependent.
	_, e := f.db.Exec(ctx, `UPDATE machines SET info='{"ports":["udp/40501"]}' WHERE id='front-b'`)
	must(t, e)
	user := f.device(t)
	_, e = user.Login(ctx, mail, pass, "group-test")
	must(t, e)
	m1 := api.FrontMember{Machine: "front-a", Weight: 3}
	m2 := api.FrontMember{Machine: "front-b", Weight: 1}
	pool := api.FrontPool{Name: "区域接入", Strategy: "failover", Members: []api.FrontMember{m1, m1}}
	expect(t, f.admin.Do(ctx, "POST", "/v1/admin/front-pools/save", pool, nil) != nil, "duplicate group members")
	pool.Members[1] = m2
	pool = savePool(t, f, pool)
	in := api.RouteInput{Key: "tunnel-test-group-001", Mode: "tunnel", Name: "多前置", Pool: pool.ID, Relay: "relay-1", Exit: "exit-1", Rate: 10000, Plans: []string{"test"}}
	// The same port on two different fronts is valid. The shared relay
	// needs consecutive listeners on one host and cannot exceed the range.
	custom := in
	custom.Port, custom.RelayPort, custom.ExitPort = 41977, 49998, 30977
	preview := previewRoute(t, f, custom)
	expect(t, len(preview.Nodes) == 5, "incomplete custom plan")
	for i, want := range []int{41977, 49998, 41977, 49999, 30977} {
		expect(t, preview.Nodes[i].Port == want, "wrong listener on branch slot %d", i)
	}
	custom.RelayPort = 49999
	expect(t, f.admin.Do(ctx, "POST", "/v1/admin/routes/preview", custom, nil) != nil, "relay range overflow accepted")
	p := previewRoute(t, f, in)
	expect(t, len(p.Nodes) == 5 && p.Nodes[2].Port == 40502 && p.Nodes[3].Port == 35502, "branch layout")
	pool.Name = "双入口"
	pool = savePool(t, f, pool)
	expect(t, f.admin.Do(ctx, "POST", "/v1/admin/routes/apply", api.RouteApproval{Input: p.Input, Digest: p.Digest}, nil) != nil, "changed pool allowed")
	p = previewRoute(t, f, in)
	stage(t, f, p)
	expect(t, f.admin.Do(ctx, "POST", "/v1/admin/front-pools/"+pool.ID+"/remove", api.TemplateDelete{Version: pool.Version}, nil) != nil, "in-use group removed")
	activation(t, f, hosts, p)
	assertProbeStages(t, getDeploymentReport(t, f, p), 2, 4, "not_configured")
	lookup := func() api.Line {
		nw, e := user.Network(ctx)
		must(t, e)
		expect(t, len(nw.Groups) == 0, "front pool was exposed as a selectable group")
		for _, l := range nw.Lines {
			if l.ID == p.Line {
				return l
			}
		}
		return api.Line{}
	}
	line := lookup()
	expect(t, line.Address == p.Nodes[0].Address && line.Entrances != nil && !line.Entrances.Race && line.Entrances.Fallback[0] == p.Nodes[2].Address, "primary and backup")
	echoLine(t, user, p.Line)
	// Simulate a local path failure without changing panel health.
	grantCount := func() int {
		var n int
		must(t, f.db.QueryRow(ctx, "SELECT count(*) FROM grants WHERE line_id=$1", p.Line).Scan(&n))
		return n
	}
	initial := grantCount()
	line.Address = "127.0.0.1:1"
	roots, e := client.Trust(f.svc.CA.Root.Raw).Pool()
	must(t, e)
	pick, e := user.Choose(ctx, []api.Line{line}, roots, "", 3*time.Second)
	must(t, e)
	defer pick.Close()
	expect(t, pick.Line.Address == p.Nodes[2].Address, "client did not fail over")
	expect(t, grantCount() == initial+1, "fallback issued extra authorizations")
	line.Entrances.Race = true
	extra, e := user.Connect(ctx, line, roots)
	must(t, e)
	_ = extra.CloseWithError(0, "test")
	expect(t, grantCount() == initial+2, "direct SDK did not use one grant")
	hosts[1].Close()
	_, e = f.db.Exec(ctx, `UPDATE machines SET seen=now()-interval '31 seconds' WHERE id='front-a'`)
	must(t, e)
	line = lookup()
	expect(t, line.Address == p.Nodes[2].Address && line.Entrances == nil, "stale primary still advertised")
	echoLine(t, user, p.Line)
	_, e = f.db.Exec(ctx, `UPDATE machines SET enabled=false WHERE id='relay-1'`)
	must(t, e)
	expect(t, lookup().ID == "", "tunnel loss did not hide line")
	_, e = f.db.Exec(ctx, `UPDATE machines SET enabled=true WHERE id='relay-1';UPDATE machines SET enabled=false WHERE id='exit-1'`)
	must(t, e)
	expect(t, lookup().ID == "", "shared exit loss did not hide line")
	_, e = user.Grant(ctx, p.Line)
	expect(t, e != nil, "unavailable route granted")
}

func TestServerPoolOrder(t *testing.T) {
	f, _ := routeFixture(t, "front-a", "front-b")
	ctx := t.Context()
	members := []api.FrontMember{{Machine: "front-b", Weight: 3}, {Machine: "front-a", Weight: 1}}
	a := savePool(t, f, api.FrontPool{Name: "A", Strategy: "weighted", Members: members})
	b := savePool(t, f, api.FrontPool{Name: "B", Strategy: "auto"})
	ops, _ := f.staffAccount(t, "sortops", "ops")
	path := "/v1/admin/front-pools"
	sort := func(before, after []string) error {
		return ops.Do(ctx, "POST", path+"/sort", map[string]any{"before": before, "after": after}, nil)
	}
	before, after := []string{a.ID, b.ID}, []string{b.ID, a.ID}
	expect(t, sort(before, []string{a.ID, a.ID}) != nil, "duplicate accepted")
	must(t, sort(before, after))
	expect(t, sort(before, before) != nil, "stale order accepted")
	must(t, f.svc.Migrate(ctx))
	var rows []api.FrontPool
	must(t, f.admin.Do(ctx, "GET", path, nil, &rows))
	expect(t, len(rows) == 2 && rows[0].ID == b.ID && rows[1].ID == a.ID, "sort lost on migration")
	expect(t, rows[1].Version == a.Version && len(rows[1].Members) == 2 && rows[1].Members[0].Machine == "front-b" && rows[1].Members[0].Weight == 3, "sort changed routing")
}
