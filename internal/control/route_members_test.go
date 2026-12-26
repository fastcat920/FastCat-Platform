package control_test

import (
	"fastcat.local/platform/api"
	"testing"
)

func TestRouteManualMembers(t *testing.T) {
	ctx := t.Context()
	f, hosts := routeFixture(t, "exit-1", "front-a", "front-b", "relay-a")
	_, err := f.db.Exec(ctx, `UPDATE machines SET info='{"ports":["udp/40501"]}' WHERE id='front-b'`)
	must(t, err)
	const groups = "/v1/admin/line-groups"
	var folder api.LineGroup
	must(t, f.admin.Do(ctx, "POST", groups+"/save", api.LineGroup{Name: "不下发的目录"}, &folder))
	m1 := api.FrontMember{Machine: "front-a", Weight: 6}
	m2 := api.FrontMember{Machine: "front-b", Weight: 4}
	pool := savePool(t, f, api.FrontPool{Name: "同一组", Strategy: "auto", Members: []api.FrontMember{m1, m2}})
	in := api.RouteInput{Key: "manual-members-001", Mode: "tunnel", Name: "指定入口", Exit: "exit-1", Relay: "relay-a", Folder: folder.ID, Rate: 10000, Plans: []string{"test"}, Fronts: []api.FrontMember{m2, m1}, FrontStrategy: "failover"}
	for _, change := range []func(*api.RouteInput){
		func(x *api.RouteInput) { x.Mode = "direct"; x.Relay = "" },
		func(x *api.RouteInput) { x.Front = m1.Machine },
		func(x *api.RouteInput) { x.Pool = pool.ID },
		func(x *api.RouteInput) { x.Fronts = []api.FrontMember{m2, m2} },
		func(x *api.RouteInput) { x.Fronts = []api.FrontMember{{Machine: "front-a", Weight: 101}} },
		func(x *api.RouteInput) { x.Relay = m1.Machine },
		func(x *api.RouteInput) { x.FrontStrategy = "unknown" },
		func(x *api.RouteInput) { x.Folder = "lg-unknown" },
		func(x *api.RouteInput) { x.Fronts = make([]api.FrontMember, 9) },
	} {
		bad := in
		change(&bad)
		expect(t, f.admin.Do(ctx, "POST", "/v1/admin/routes/preview", bad, nil) != nil, "ambiguous route accepted %+v", bad)
	}
	p := previewRoute(t, f, in)
	expect(t, p.PoolVersion == 0 && p.Nodes[0].Weight == 4 && p.Nodes[2].Weight == 6, "lost manual selection")
	stage(t, f, p)
	expect(t, f.admin.Do(ctx, "POST", groups+"/"+folder.ID+"/remove", api.TemplateDelete{Version: folder.Version}, nil) != nil, "removed pending group")
	activation(t, f, hosts, p)
	assertProbeStages(t, getDeploymentReport(t, f, p), 2, 4, "not_configured")
	pool.Members = []api.FrontMember{m1}
	pool = savePool(t, f, pool)
	must(t, f.svc.ReconcileRoutes(ctx))
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/front-pools/"+pool.ID+"/remove", api.TemplateDelete{Version: pool.Version}, nil))
	var folders []api.LineGroup
	must(t, f.admin.Do(ctx, "GET", groups, nil, &folders))
	expect(t, len(folders) == 1 && folders[0].Version == 2 && len(folders[0].Lines) == 1 && folders[0].Lines[0] == p.Line, "line membership missing")
	var count int
	must(t, f.db.QueryRow(ctx, "SELECT count(*) FROM route_jobs WHERE line_id=$1", p.Line).Scan(&count))
	expect(t, count == 1, "frozen route staged on pool change")
	user := f.device(t)
	_, err = user.Login(ctx, mail, pass, "manual")
	must(t, err)
	nw, err := user.Network(ctx)
	must(t, err)
	expect(t, len(nw.Groups) == 0, "admin group leaked into customer inventory")
	var line api.Line
	for _, v := range nw.Lines {
		if v.ID == p.Line {
			line = v
		}
	}
	expect(t, line.Address == p.Nodes[0].Address && line.Entrances != nil && !line.Entrances.Race && line.Entrances.Fallback[0] == p.Nodes[2].Address, "wrong selected entry order")
	echoLine(t, user, p.Line)
}
