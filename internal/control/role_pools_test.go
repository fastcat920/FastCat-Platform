package control_test

import (
	"slices"
	"testing"

	"fastcat.local/platform/api"
	"fastcat.local/platform/network/service"
)

func syncPaths(t *testing.T, f *fixture, hosts []*service.Machine, p api.RoutePlan) {
	t.Helper()
	paths := append([]api.RouteVariant{{Nodes: p.Nodes}}, p.Alternates...)
	for _, v := range paths {
		for i := len(v.Nodes) - 1; i >= 0; i-- {
			n := v.Nodes[i]
			for _, h := range hosts {
				if h.Host.Remote.Agent == n.Machine {
					must(t, h.Sync(t.Context()))
				}
			}
			waitService(t, f, n.ID)
		}
	}
}
func currentPath(t *testing.T, f *fixture, line, state string) api.RoutePlan {
	t.Helper()
	var p api.RoutePlan
	must(t, f.db.QueryRow(t.Context(), "SELECT plan FROM route_jobs WHERE line_id=$1 AND state=$2", line, state).Scan(&p))
	return p
}

func TestCreateRouteBatch(t *testing.T) {
	ctx := t.Context()
	f, hosts := routeFixture(t, "exit-a", "exit-b", "front-a")
	_, err := f.db.Exec(ctx, `UPDATE machines SET info='{"ports":["udp/30501"]}' WHERE id='exit-b'`)
	must(t, err)
	source := savePool(t, f, api.FrontPool{Name: "批量落地", Strategy: "fixed", Members: []api.FrontMember{{Machine: "exit-a", Weight: 1}, {Machine: "exit-b", Weight: 2}}})
	template := api.RouteInput{Mode: "forward", Name: "亚洲", Front: "front-a", Rate: 12500, Plans: []string{"test"}}
	in := api.BatchRoutes{Key: "create-batch-0001", Kind: "create", Template: &template, Target: source.ID}
	const url = "/v1/admin/routes/batch/"
	var view api.BatchRoutesPlan
	preview := func() error { view = api.BatchRoutesPlan{}; return f.admin.Do(ctx, "POST", url+"preview", in, &view) }
	apply := func() error {
		return f.admin.Do(ctx, "POST", url+"apply", api.BatchRoutesApproval{Input: view.Input, Digest: view.Digest}, nil)
	}
	template.Port = 42001
	expect(t, preview() != nil, "explicit listener collision")
	template.Port = 0
	must(t, preview())
	expect(t, len(view.Plans) == 2 && view.Plans[1].Input.Name == "亚洲 02" && view.Plans[0].Nodes[0].Port != view.Plans[1].Nodes[0].Port, "bad expansion")
	source.Name = "改名"
	source = savePool(t, f, source)
	expect(t, apply() != nil, "stale batch staged")
	var count int
	must(t, f.db.QueryRow(ctx, "SELECT count(*) FROM route_jobs").Scan(&count))
	expect(t, count == 0, "stale expansion had side effects")
	in.Target = ""
	in.Exits = []string{"exit-a", "exit-a"}
	expect(t, preview() != nil, "duplicates accepted")
	in.Exits = []string{"exit-b", "exit-a"}
	must(t, preview())
	expect(t, view.Plans[0].Input.Exit == "exit-b", "explicit order ignored")
	in.Exits = nil
	in.Target = source.ID
	must(t, preview())
	must(t, apply())
	must(t, apply())
	for _, p := range view.Plans {
		syncPaths(t, f, hosts, p)
	}
	must(t, f.svc.ReconcileRoutes(ctx))
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/front-pools/"+source.ID+"/remove", api.TemplateDelete{Version: source.Version}, nil))
	user := f.device(t)
	_, err = user.Login(ctx, mail, pass, "batch")
	must(t, err)
	for _, p := range view.Plans {
		assertJob(t, f, p.Input.Key, "active")
		echoLine(t, user, p.Line)
	}
	must(t, f.db.QueryRow(ctx, "SELECT count(*) FROM route_jobs").Scan(&count))
	expect(t, count == 2, "duplicate jobs")
}

func TestRoleGroupRelay(t *testing.T) {
	ctx := t.Context()
	f, hosts := routeFixture(t, "exit-1", "front-a", "relay-a", "relay-b")
	_, err := f.db.Exec(ctx, `UPDATE machines SET info='{"ports":["tcp/35501"]}' WHERE id='relay-b'`)
	must(t, err)
	members := []api.FrontMember{{Machine: "relay-a", Weight: 1}, {Machine: "relay-b", Weight: 3}}
	group := savePool(t, f, api.FrontPool{Name: "欧洲中继", Strategy: "failover", Members: members})
	entry := savePool(t, f, api.FrontPool{Name: "入口", Strategy: "weighted", Members: []api.FrontMember{{Machine: "front-a", Weight: 3}}})
	in := api.RouteInput{Key: "role-tunnel-0001", Mode: "tunnel", Name: "中继调度", Exit: "exit-1", Pool: entry.ID, RelayPool: group.ID, Rate: 14000, Plans: []string{"test"}}
	in.Relay = "relay-a"
	expect(t, f.admin.Do(ctx, "POST", "/v1/admin/routes/preview", in, nil) != nil, "ambiguous relay")
	in.Relay = ""
	p := previewRoute(t, f, in)
	expect(t, len(p.Alternates) == 1 && p.Nodes[1].Machine == "relay-a" && p.Alternates[0].Nodes[1].Machine == "relay-b", "bad relay paths")
	stage(t, f, p)
	expect(t, f.admin.Do(ctx, "POST", "/v1/admin/front-pools/"+group.ID+"/remove", api.TemplateDelete{Version: 1}, nil) != nil, "deleted pending pool")
	syncPaths(t, f, hosts, p)
	must(t, f.svc.ReconcileRoutes(ctx))
	assertJob(t, f, p.Input.Key, "active")
	user := f.device(t)
	_, err = user.Login(ctx, mail, pass, "relay")
	must(t, err)
	echoLine(t, user, p.Line)
	entry.Members[0].Weight = 5
	savePool(t, f, entry)
	must(t, f.svc.ReconcileRoutes(ctx))
	updated := currentPath(t, f, p.Line, "active")
	expect(t, updated.Nodes[0].Weight == 5 && updated.Alternates[0].Nodes[0].Weight == 5 && updated.Nodes[2].ID == p.Nodes[2].ID && updated.Alternates[0].Nodes[2].ID == p.Alternates[0].Nodes[2].ID, "front-only edit rotated warm paths")
	group.Members = []api.FrontMember{members[1], members[0]}
	savePool(t, f, group)
	must(t, f.svc.ReconcileRoutes(ctx))
	changed := currentPath(t, f, p.Line, "active")
	expect(t, changed.Nodes[1].Machine == "relay-b" && changed.Nodes[2].ID == p.Alternates[0].Nodes[2].ID && changed.Alternates[0].Nodes[2].ID == p.Nodes[2].ID, "relay reorder did not reuse standby")
	echoLine(t, user, p.Line)
}

func TestRoleGroupOutlet(t *testing.T) {
	ctx := t.Context()
	f, hosts := routeFixture(t, "exit-1", "outlet-a", "outlet-b")
	_, err := f.db.Exec(ctx, `UPDATE machines SET info='{"ports":["tcp/45501"]}' WHERE id='outlet-b'`)
	must(t, err)
	a := api.FrontMember{Machine: "outlet-a", Weight: 1}
	b := api.FrontMember{Machine: "outlet-b", Weight: 3}
	group := savePool(t, f, api.FrontPool{Name: "出口组", Strategy: "weighted", Members: []api.FrontMember{a, b}})
	in := api.RouteInput{Key: "role-outlet-0001", Mode: "direct", Name: "出口调度", Exit: "exit-1", OutletPool: group.ID, Rate: 11000, Plans: []string{"test"}}
	direct := previewRoute(t, f, in)
	expect(t, len(direct.Alternates) == 1 && direct.Digest == previewRoute(t, f, in).Digest, "unstable weighted choice")
	var policy api.EgressPolicy
	policyIn := api.EgressPolicy{Name: "测试域名", Default: "deny", Rules: []api.EgressRule{{Priority: 1, Prefix: "127.0.0.1/32", Action: "pool:" + group.ID}}}
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/egress/save", policyIn, &policy))
	expect(t, f.admin.Do(ctx, "POST", "/v1/admin/front-pools/"+group.ID+"/remove", api.TemplateDelete{Version: group.Version}, nil) != nil, "policy lost referenced group")
	in.OutletPool = ""
	in.Policy = policy.ID
	p := previewRoute(t, f, in)
	expect(t, len(p.Bindings) == 1 && p.Nodes[1].Machine != p.Alternates[0].Nodes[1].Machine, "warm outlet missing")
	stage(t, f, p)
	syncPaths(t, f, hosts, p)
	must(t, f.svc.ReconcileRoutes(ctx))
	assertJob(t, f, p.Input.Key, "active")
	user := f.device(t)
	_, err = user.Login(ctx, mail, pass, "outlet")
	must(t, err)
	echoLine(t, user, p.Line)
	// Do not publish a draft policy when synchronizing a role.
	policy.Rules[0].Action = "deny"
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/egress/save", policy, nil))
	group.Members = slices.DeleteFunc(group.Members, func(m api.FrontMember) bool { return m.Machine == p.Nodes[1].Machine })
	group = savePool(t, f, group)
	var sync []api.PoolSync
	must(t, f.admin.Do(ctx, "GET", "/v1/admin/front-pools/sync", nil, &sync))
	expect(t, len(sync) == 1 && sync[0].State == "queued", "missing role sync queue")
	must(t, f.svc.ReconcileRoutes(ctx))
	active := currentPath(t, f, p.Line, "active")
	expect(t, active.Policy.Version == 1 && active.Nodes[0].ID == p.Alternates[0].Nodes[0].ID && len(active.Alternates) == 0, "wrong policy or path after outlet change")
	echoLine(t, user, p.Line)
	group.Members = append(group.Members, api.FrontMember{Machine: "exit-1", Weight: 1})
	savePool(t, f, group)
	must(t, f.svc.ReconcileRoutes(ctx))
	must(t, f.admin.Do(ctx, "GET", "/v1/admin/front-pools/sync", nil, &sync))
	expect(t, len(sync) == 1 && sync[0].State == "failed" && sync[0].Reason == "route_cycle", "cycle did not block unsafe sync")
	echoLine(t, user, p.Line)
}

func TestRoleGroupStrategies(t *testing.T) {
	ctx := t.Context()
	f, _ := routeFixture(t, "exit-a", "exit-b", "outlet-a", "outlet-b")
	a := api.FrontMember{Machine: "outlet-a", Weight: 1}
	b := api.FrontMember{Machine: "outlet-b", Weight: 2}
	group := savePool(t, f, api.FrontPool{Name: "策略", Strategy: "auto", Members: []api.FrontMember{a, b}})
	template := api.RouteInput{Mode: "direct", Name: "分配", OutletPool: group.ID, Rate: 10000, Plans: []string{"test"}}
	in := api.BatchRoutes{Key: "schedule-auto-001", Kind: "create", Template: &template, Exits: []string{"exit-a", "exit-b"}}
	var batch api.BatchRoutesPlan
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/routes/batch/preview", in, &batch))
	expect(t, batch.Plans[0].Nodes[1].Machine == a.Machine && batch.Plans[1].Nodes[1].Machine == b.Machine, "batch allocation ignored the first route")
	group.Strategy = "fixed"
	group = savePool(t, f, group)
	template.Key = "schedule-fixed-001"
	template.Exit = "exit-a"
	p := previewRoute(t, f, template)
	expect(t, len(p.Alternates) == 0 && p.Nodes[1].Machine == a.Machine, "fixed must not allocate a backup")
	template.Outlet = "outlet-a"
	expect(t, f.admin.Do(ctx, "POST", "/v1/admin/routes/preview", template, nil) != nil, "outlet cannot use both a group and a host")
	template.Outlet = ""
	template.Policy = "unknown"
	expect(t, f.admin.Do(ctx, "POST", "/v1/admin/routes/preview", template, nil) != nil, "policy and group cannot coexist")
}

func TestRoleGroupSyncFailure(t *testing.T) {
	ctx := t.Context()
	f, hosts := routeFixture(t, "exit-a", "outlet-a", "outlet-b")
	a := api.FrontMember{Machine: "outlet-a", Weight: 1}
	b := api.FrontMember{Machine: "outlet-b", Weight: 1}
	g := savePool(t, f, api.FrontPool{Name: "增量更新", Strategy: "failover", Members: []api.FrontMember{a}})
	p := previewRoute(t, f, api.RouteInput{Key: "sync-role-fail-01", Mode: "direct", Name: "独立出口", Exit: "exit-a", OutletPool: g.ID, Rate: 10000, Plans: []string{"test"}})
	stage(t, f, p)
	activation(t, f, hosts, p)
	g.Members = append(g.Members, b)
	var saved api.FrontPool
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/front-pools/save", struct {
		api.FrontPool
		Sync bool `json:"sync_routes"`
	}{g, false}, &saved))
	must(t, f.svc.ReconcileRoutes(ctx))
	var queue []api.PoolSync
	must(t, f.admin.Do(ctx, "GET", "/v1/admin/front-pools/sync", nil, &queue))
	expect(t, len(queue) == 0, "unapproved group change was applied")
	retry := func() {
		must(t, f.admin.Do(ctx, "POST", "/v1/admin/front-pools/"+g.ID+"/sync", api.TemplateDelete{Version: saved.Version}, nil))
	}
	retry()
	must(t, f.svc.ReconcileRoutes(ctx))
	pending := currentPath(t, f, p.Line, "pending")
	expect(t, len(pending.Alternates) == 1 && pending.Nodes[0].ID == p.Nodes[0].ID, "existing endpoint changed before rollout")
	_, err := f.db.Exec(ctx, "UPDATE agent_status SET reason='listen' WHERE agent_id=$1", pending.Alternates[0].Nodes[1].ID)
	must(t, err)
	must(t, f.svc.ReconcileRoutes(ctx))
	assertJob(t, f, p.Input.Key, "active")
	assertJob(t, f, pending.Input.Key, "failed")
	must(t, f.admin.Do(ctx, "GET", "/v1/admin/front-pools/sync", nil, &queue))
	expect(t, len(queue) == 1 && queue[0].State == "failed", "standby error not reported")
	_, err = f.db.Exec(ctx, `UPDATE machines SET info='{"ports":["tcp/45501"]}' WHERE id='outlet-b'`)
	must(t, err)
	retry()
	must(t, f.svc.ReconcileRoutes(ctx))
	pending = currentPath(t, f, p.Line, "pending")
	syncPaths(t, f, hosts, pending)
	must(t, f.svc.ReconcileRoutes(ctx))
	assertJob(t, f, pending.Input.Key, "active")
	expect(t, pending.Nodes[1].ID == p.Nodes[1].ID && pending.Nodes[0].Port == p.Nodes[0].Port, "untouched primary rotated")
}
