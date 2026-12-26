package control_test

import (
	"testing"

	"fastcat.local/platform/api"
	"fastcat.local/platform/network/service"
	"fastcat.local/platform/sdk/client"
)

func TestChainOrderedRelays(t *testing.T) {
	ctx := t.Context()
	f, hosts := routeFixture(t, "exit-1", "front-a", "relay-a", "relay-b")
	relay := savePool(t, f, api.FrontPool{Name: "中继二", Strategy: "failover", Members: []api.FrontMember{{Machine: "relay-b", Weight: 1}}})
	in := api.RouteInput{Key: "order-2-relay-001", Mode: "tunnel", Name: "两跳中继", Exit: "exit-1", Front: "front-a", Relay: "relay-a", RelayPort: 35801, Rate: 10000, Plans: []string{"test"}}
	for _, h := range []api.RelayHop{{Machine: "front-a"}, {Machine: "relay-a"}, {Pool: relay.ID, Machine: "relay-b"}, {Machine: "relay-b", Port: 50600}, {}} {
		in.ExtraRelays = []api.RelayHop{h}
		expect(t, f.admin.Do(ctx, "POST", "/v1/admin/routes/preview", in, nil) != nil, "invalid chain accepted: %+v", h)
	}
	in.ExtraRelays = []api.RelayHop{{Pool: relay.ID, Port: 35811}}
	p := previewRoute(t, f, in)
	expect(t, len(p.Nodes) == 4 && p.Nodes[1].Machine == "relay-a" && p.Nodes[2].Machine == "relay-b" && p.Nodes[2].Port == 35811, "wrong path %+v", p.Nodes)
	stage(t, f, p)
	activation(t, f, hosts, p)
	user := f.device(t)
	_, err := user.Login(ctx, mail, pass, "relay")
	must(t, err)
	echoLine(t, user, p.Line)
	var report api.RouteReport
	must(t, f.db.QueryRow(ctx, "SELECT report FROM route_jobs WHERE id=$1", p.Input.Key).Scan(&report))
	expect(t, len(report.Links) == 3, "missing diagnostic segments: %+v", report)
	for i, l := range report.Links {
		expect(t, l.From == p.Nodes[i].ID && l.To == p.Nodes[i+1].ID && l.State == "ok", "incorrect link %+v", l)
	}
	relay.Members[0].Weight = 10
	savePool(t, f, relay)
	must(t, f.svc.ReconcileRoutes(ctx))
	updated := currentPath(t, f, p.Line, "active")
	expect(t, updated.Input.Key != p.Input.Key && updated.Nodes[2].ID == p.Nodes[2].ID, "group change lost relay")
	echoLine(t, user, p.Line)
}

func TestChainCombinedEntries(t *testing.T) {
	ctx := t.Context()
	f, hosts := routeFixture(t, "exit-1", "front-a", "relay-a", "front-b")
	_, err := f.db.Exec(ctx, `UPDATE machines SET info='{"ports":["udp/40501"]}' WHERE id='front-b'`)
	must(t, err)
	m1 := api.FrontMember{Machine: "front-a", Weight: 3}
	m2 := api.FrontMember{Machine: "front-b", Weight: 5}
	a := savePool(t, f, api.FrontPool{Name: "一", Strategy: "weighted", Members: []api.FrontMember{m1}})
	b := savePool(t, f, api.FrontPool{Name: "二", Strategy: "auto", Members: []api.FrontMember{m1}})
	in := api.RouteInput{Key: "merged-front-0001", Mode: "tunnel", Name: "多前置组", Exit: "exit-1", Relay: "relay-a", EntryPools: []string{a.ID, b.ID}, FrontStrategy: "weighted", Fronts: []api.FrontMember{{Machine: "front-a", Weight: 7}}, Rate: 10000, Plans: []string{"test"}}
	p := previewRoute(t, f, in)
	expect(t, len(p.Nodes) == 3 && len(p.EntryGroups) == 2 && p.Nodes[0].Weight == 7, "wrong merged members %+v", p.Nodes)
	stage(t, f, p)
	activation(t, f, hosts, p)
	user := f.device(t)
	_, err = user.Login(ctx, mail, pass, "combined")
	must(t, err)
	first, err := user.Network(ctx)
	must(t, err)
	echoLine(t, user, p.Line)
	expect(t, f.admin.Do(ctx, "POST", "/v1/admin/front-pools/"+a.ID+"/remove", api.TemplateDelete{Version: a.Version}, nil) != nil, "deleted group in use")
	a.Members[0].Weight = 9
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/front-pools/save", struct {
		api.FrontPool
		Sync bool `json:"sync_routes"`
	}{a, false}, nil))
	b.Members = append(b.Members, m2)
	b = savePool(t, f, b)
	must(t, f.svc.ReconcileRoutes(ctx))
	next := currentPath(t, f, p.Line, "pending")
	expect(t, next.Rollout != nil && next.Rollout.Pool == b.ID && len(next.Nodes) == 5 && next.Nodes[0].ID == p.Nodes[0].ID && next.Nodes[1].ID == p.Nodes[1].ID && next.Nodes[4].ID == p.Nodes[2].ID && next.EntryGroups[0].Version == a.Version, "bad incremental plan %+v", next)
	activation(t, f, hosts, next)
	latest, err := user.Network(ctx)
	must(t, err)
	expect(t, latest.Version != first.Version, "network did not refresh")
	echoLine(t, user, p.Line)
	b.Members = []api.FrontMember{{Machine: "relay-a", Weight: 1}}
	savePool(t, f, b)
	must(t, f.svc.ReconcileRoutes(ctx))
	expect(t, currentPath(t, f, p.Line, "active").Input.Key == next.Input.Key, "bad group displaced active path")
	echoLine(t, user, p.Line)
}

func TestChainEnrollmentAfterHeartbeat(t *testing.T) {
	ctx := t.Context()
	f, hosts := routeFixture(t, "exit-1", "front-a")
	group := savePool(t, f, api.FrontPool{Name: "入组", Strategy: "failover", Members: []api.FrontMember{{Machine: "front-a", Weight: 1}}})
	in := api.RouteInput{Key: "enroll-on-heartbeat", Mode: "forward", Name: "前置组", Exit: "exit-1", Pool: group.ID, Rate: 10000, Plans: []string{"test"}}
	p := previewRoute(t, f, in)
	stage(t, f, p)
	activation(t, f, hosts, p)
	var pending api.MachineInput
	// The prepared response contains extra UI metadata, so select the ID via
	// the inventory just as the install drawer does.
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/machines/prepare", map[string]any{"name": "edge-new", "address": "new.example.invalid", "pool": group.ID}, nil))
	var list []api.Machine
	must(t, f.admin.Do(ctx, "GET", "/v1/admin/machines", nil, &list))
	for _, h := range list {
		if h.Name == "edge-new" {
			pending = h.MachineInput
		}
	}
	var ticket api.MachineTicket
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/machines/invite", pending, &ticket))
	dir := t.TempDir()
	must(t, service.Bind(ctx, client.Client{HTTP: f.admin.HTTP, Base: f.admin.Base}, dir, ticket.Token))
	must(t, f.svc.ReconcileRoutes(ctx))
	var sync []api.PoolSync
	must(t, f.admin.Do(ctx, "GET", "/v1/admin/front-pools/sync", nil, &sync))
	expect(t, len(sync) == 1 && sync[0].State == "queued", "did not wait for enrollment heartbeat: %+v", sync)
	credentials, err := service.Load(dir)
	must(t, err)
	h, err := credentials.Runtime(dir, f.admin.HTTP)
	must(t, err)
	newHost := &service.Machine{Host: h}
	t.Cleanup(newHost.Close)
	must(t, newHost.Sync(ctx))
	_, err = f.db.Exec(ctx, `UPDATE machines SET address='::1',info='{"ports":["udp/40501"]}' WHERE id=$1`, ticket.ID)
	must(t, err)
	must(t, f.svc.ReconcileRoutes(ctx))
	next := currentPath(t, f, p.Line, "pending")
	expect(t, len(next.Nodes) == 3 && next.Nodes[1].Machine == ticket.ID && next.Nodes[0].ID == p.Nodes[0].ID, "wrong automatic deployment: %+v", next)
	activation(t, f, append(hosts, newHost), next)
}

func TestChainGroupStartsDisabled(t *testing.T) {
	ctx := t.Context()
	f, hosts := routeFixture(t, "exit-1")
	var group struct{ ID string }
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/access-groups", map[string]any{"name": "分组", "lines": []string{}, "plans": []string{"test"}}, &group))
	p := previewRoute(t, f, api.RouteInput{Key: "group-disabled-0001", Mode: "direct", Name: "新节点", Exit: "exit-1", Rate: 10000, Plans: []string{}, AccessGroups: []string{group.ID}})
	stage(t, f, p)
	activation(t, f, hosts, p)
	var enabled, direct bool
	var revision int64
	must(t, f.db.QueryRow(ctx, "SELECT enabled,revision,EXISTS(SELECT FROM plan_lines WHERE line_id=$1) FROM lines WHERE id=$1", p.Line).Scan(&enabled, &revision, &direct))
	expect(t, !enabled && !direct, "unexpected publication or direct binding")
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/lines/"+p.Line+"/settings", map[string]any{"name": "新节点", "enabled": true, "rate_bp": 10000, "revision": revision, "plans": []string{}}, nil))
	user := f.device(t)
	_, err := user.Login(ctx, mail, pass, "group")
	must(t, err)
	echoLine(t, user, p.Line)
}
