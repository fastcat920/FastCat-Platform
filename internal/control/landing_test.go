package control_test

import (
	"testing"
	"time"

	"fastcat.local/platform/api"
)

func TestSharedLandingLifecycle(t *testing.T) {
	ctx := t.Context()
	f, hosts := routeFixture(t, "exit-1", "edge-1", "outlet-1")
	user := f.device(t)
	_, err := user.Login(ctx, mail, pass, "shared")
	must(t, err)
	input := api.RouteInput{Key: "landing-original-001", Name: "direct", Mode: "direct", Exit: "exit-1", Landing: "auto", Rate: 10000, Plans: []string{"test"}}
	base := previewRoute(t, f, input)
	stage(t, f, base)
	activation(t, f, hosts, base)
	id := base.Nodes[0].ID
	child := input
	child.Key, child.Name, child.Mode, child.Front, child.Rate = "landing-consumer-001", "front", "forward", "edge-1", 25000
	p := previewRoute(t, f, child)
	expect(t, p.LandingSource == base.Line && p.Nodes[1].ID == id, "did not borrow landing: %+v", p)
	mismatch := child
	mismatch.Landing = "shared"
	mismatch.SharedExit = id
	mismatch.Outlet = "outlet-1"
	expect(t, f.admin.Do(ctx, "POST", "/v1/admin/routes/preview", mismatch, nil) != nil, "incompatible outlet accepted")
	mismatch.Outlet = ""
	mismatch.ExitPort = 38998
	expect(t, f.admin.Do(ctx, "POST", "/v1/admin/routes/preview", mismatch, nil) != nil, "different listener accepted")
	mismatch.ExitPort = 0
	mismatch.Landing = "private"
	mismatch.SharedExit = ""
	fresh := previewRoute(t, f, mismatch)
	expect(t, fresh.LandingSource == "" && fresh.Nodes[1].ID != id, "private reused")
	stage(t, f, p)
	stage(t, f, p)
	_, err = user.Grant(ctx, p.Line)
	expect(t, err != nil, "pending line granted")
	activation(t, f, hosts, p)
	echoLine(t, user, base.Line)
	echoLine(t, user, p.Line)
	eventually(t, 12*time.Second, func() bool {
		var n int
		must(t, f.db.QueryRow(ctx, `SELECT count(DISTINCT g.line_id) FROM usage_batches u JOIN grants g ON g.id=u.grant_id WHERE u.agent_id=$1`, id).Scan(&n))
		return n == 2
	})
	for line, want := range map[string]int64{base.Line: 4, p.Line: 10} {
		var billed int64
		must(t, f.db.QueryRow(ctx, `SELECT sum(u.billed) FROM usage_batches u JOIN grants g ON g.id=u.grant_id WHERE g.line_id=$1`, line).Scan(&billed))
		expect(t, billed == want, "wrong billed bytes %v/%v", billed, want)
	}
	var totals []api.EntryTraffic
	must(t, f.admin.Do(ctx, "GET", "/v1/admin/routes/traffic", nil, &totals))
	expect(t, len(totals) == 2 && totals[0].Line != totals[1].Line && totals[0].Up == 2 && totals[1].Up == 2, "incorrect usage split: %+v", totals)
	archive := func(p api.RoutePlan) {
		must(t, f.admin.Do(ctx, "POST", "/v1/admin/lines/"+p.Line+"/settings", api.LineSettings{Name: p.Input.Name, Enabled: false, RateBP: p.Input.Rate, Plans: p.Input.Plans, Revision: 1}, nil))
		must(t, f.admin.Do(ctx, "POST", "/v1/admin/routes/"+p.Input.Key+"/archive", api.RouteRef{ID: p.Line, Revision: 2}, nil))
	}
	archive(base)
	must(t, hosts[0].Sync(ctx))
	_, err = user.Grant(ctx, base.Line)
	expect(t, err != nil, "archived line granted")
	echoLine(t, user, p.Line)
	input.Key = "landing-consumer-002"
	input.Landing, input.SharedExit = "shared", id
	other := previewRoute(t, f, input)
	expect(t, other.Nodes[0].ID == id, "lost slot after original retirement")
	stage(t, f, other)
	f.backupLine(t, "test")
	archive(p)
	var enabled bool
	slot := func() bool {
		must(t, f.db.QueryRow(ctx, "SELECT enabled FROM machine_services WHERE agent_id=$1", id).Scan(&enabled))
		return enabled
	}
	expect(t, slot(), "pending reservation lost")
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/routes/"+input.Key+"/cancel", struct{}{}, nil))
	expect(t, !slot(), "last reference leaked")
	expect(t, f.admin.Do(ctx, "POST", "/v1/admin/routes/preview", input, nil) != nil, "released listener borrowed")
}

func TestSharedLandingGroupIsolation(t *testing.T) {
	ctx := t.Context()
	f, hosts := routeFixture(t, "exit-1", "outlet-1")
	_, err := f.db.Exec(ctx, "INSERT INTO access_groups(id,name) VALUES('test-group','testing')")
	must(t, err)
	user := f.device(t)
	_, err = user.Login(ctx, mail, pass, "independent")
	must(t, err)
	in := api.RouteInput{Key: "shared-groups-0001", Name: "original", Mode: "direct", Exit: "exit-1", Outlet: "outlet-1", Rate: 10000, Plans: []string{"test"}}
	base := previewRoute(t, f, in)
	stage(t, f, base)
	activation(t, f, hosts, base)
	in.Key, in.Name, in.Landing, in.SharedExit = "shared-groups-0002", "limited", "shared", base.Nodes[0].ID
	in.Plans = []string{}
	in.AccessGroups = []string{"test-group"}
	p := previewRoute(t, f, in)
	expect(t, p.Line != base.Line && p.Nodes[0].ID == base.Nodes[0].ID && p.Nodes[1].ID == base.Nodes[1].ID, "outlet mismatch")
	stage(t, f, p)
	activation(t, f, hosts, p)
	var enabled bool
	must(t, f.db.QueryRow(ctx, "SELECT enabled FROM lines WHERE id=$1", p.Line).Scan(&enabled))
	expect(t, !enabled, "a new group-authorized node was enabled before explicit activation")
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/lines/"+p.Line+"/settings", api.LineSettings{
		Revision: 1, Enabled: true, RateBP: in.Rate, Name: in.Name, Plans: []string{},
	}, nil))
	_, err = user.Grant(ctx, p.Line)
	expect(t, err != nil, "shared landing inherited authorization")
	_, err = user.Grant(ctx, base.Line)
	must(t, err)
	_, err = f.db.Exec(ctx, "INSERT INTO access_plans(group_id,plan_id) VALUES('test-group','test')")
	must(t, err)
	_, err = user.Grant(ctx, p.Line)
	must(t, err)
	_, err = f.db.Exec(ctx, `UPDATE agent_status SET runtime=runtime-'shared_landing' WHERE agent_id=$1`, base.Nodes[0].ID)
	must(t, err)
	in.Key = "shared-groups-0003"
	expect(t, f.admin.Do(ctx, "POST", "/v1/admin/routes/preview", in, nil) != nil, "old agent accepted")
	in.Landing, in.SharedExit = "auto", ""
	fallback := previewRoute(t, f, in)
	expect(t, fallback.LandingSource == "" && fallback.Nodes[0].ID != base.Nodes[0].ID, "old agent didn't get new service")
}
