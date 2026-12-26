package control_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/client"
)

// Upgrades and changes to inventory labels must not change a live service,
// customer access or previously recorded usage.
func TestGroupInventory(t *testing.T) {
	ctx := t.Context()
	f, hosts := routeFixture(t, "exit-1", "front-a")
	pool := savePool(t, f, api.FrontPool{Name: "旧入口", Strategy: "failover", Members: []api.FrontMember{{Machine: "front-a", Weight: 2}}})
	p := previewRoute(t, f, api.RouteInput{Key: "group-upgrade-001", Mode: "forward", Name: "测试线路", Pool: pool.ID, Exit: "exit-1", Plans: []string{"test"}, Rate: 12500})
	stage(t, f, p)
	activation(t, f, hosts, p)
	user := f.device(t)
	_, err := user.Login(ctx, mail, pass, "migration")
	must(t, err)
	nw, err := user.Network(ctx)
	must(t, err)
	roots, err := client.Trust(nw.Trust).Pool()
	must(t, err)
	var line api.Line
	for _, l := range nw.Lines {
		if l.ID == p.Line {
			line = l
		}
	}
	live, err := user.Connect(ctx, line, roots)
	must(t, err)
	defer live.CloseWithError(0, "end")
	target, _ := echo(t)
	roundtrip(t, live, target, false)
	eventually(t, 12*time.Second, func() bool {
		var count int
		must(t, f.db.QueryRow(ctx, "SELECT count(*) FROM usage_batches WHERE billed>0").Scan(&count))
		return count > 0
	})
	// Simulate pre-HA grants and compare the identity files of both hosts
	// and both provisioned services, including their certificate chains.
	_, err = f.db.Exec(ctx, "UPDATE grants SET entry_ids=NULL WHERE line_id=$1", p.Line)
	must(t, err)
	identities := func() []string {
		var result []string
		for _, h := range hosts {
			dirs := []string{h.Host.StateDir}
			for _, n := range p.Nodes {
				if n.Machine == h.Host.Remote.Agent {
					dirs = append(dirs, filepath.Join(h.Host.StateDir, "services", n.ID))
				}
			}
			for _, dir := range dirs {
				data, e := os.ReadFile(filepath.Join(dir, "identity.json"))
				must(t, e)
				result = append(result, api.Hash(data))
			}
		}
		return result
	}
	previousKeys := identities()
	expect(t, len(previousKeys) == 4, "fixture missing agent credentials")
	snapshot := func() string {
		var x string
		must(t, f.db.QueryRow(ctx, `SELECT jsonb_build_array(
  (SELECT to_jsonb(l) FROM lines l WHERE id=$1),
  (SELECT to_jsonb(m) FROM line_paths m WHERE line_id=$1),
  (SELECT jsonb_agg(r ORDER BY pos) FROM path_hops r WHERE line_id=$1),
  (SELECT jsonb_agg(to_jsonb(r)-'test_previous_standby' ORDER BY agent_id) FROM machine_services r WHERE job=$2),
  (SELECT jsonb_agg(r ORDER BY id) FROM agents r),
  (SELECT jsonb_agg(r ORDER BY plan_id) FROM plan_lines r WHERE line_id=$1),
  (SELECT jsonb_agg(to_jsonb(r)-'test_previous_entries' ORDER BY id) FROM grants r WHERE line_id=$1),
  (SELECT jsonb_agg(r ORDER BY batch_id) FROM usage_batches r),
  (SELECT plan FROM route_jobs WHERE id=$2 AND state='active')
 )::text`, p.Line, p.Input.Key).Scan(&x))
		return x
	}
	before := snapshot()
	// Hide the new columns in this disposable schema to exercise ADD COLUMN
	// against a populated database. No row is copied or deleted.
	_, err = f.db.Exec(ctx, `ALTER TABLE machine_services RENAME COLUMN standby TO test_previous_standby;
 ALTER TABLE grants RENAME COLUMN entry_ids TO test_previous_entries`)
	must(t, err)
	must(t, f.svc.Migrate(ctx))
	must(t, f.svc.Migrate(ctx))
	op, _ := f.staffAccount(t, "groupsops", "ops")
	desk, _ := f.staffAccount(t, "groupsdesk", "support")
	var pools []api.FrontPool
	must(t, op.Do(ctx, "GET", "/v1/admin/front-pools", nil, &pools))
	expect(t, len(pools) == 1 && pools[0].ID == pool.ID && pools[0].Version == pool.Version && pools[0].Members[0] == pool.Members[0], "pool changed on upgrade")
	savePool(t, f, api.FrontPool{Name: "待分配", Strategy: "auto"})
	savePool(t, f, api.FrontPool{Name: "亚洲区", Strategy: "auto", Members: []api.FrontMember{{Machine: "front-a", Weight: 1}, {Machine: "exit-1", Weight: 1}}})
	pool.Members = nil
	expect(t, op.Do(ctx, "POST", "/v1/admin/front-pools/save", pool, nil) != nil, "cleared a published pool")
	const url = "/v1/admin/line-groups"
	group := api.LineGroup{Name: "亚洲", Lines: []string{p.Line}}
	var saved api.LineGroup
	expect(t, desk.Do(ctx, "POST", url+"/save", group, nil) != nil, "support could edit groups")
	must(t, op.Do(ctx, "POST", url+"/save", group, &saved))
	stale := saved
	saved.Name = "新名称"
	must(t, op.Do(ctx, "POST", url+"/save", saved, &saved))
	expect(t, op.Do(ctx, "POST", url+"/save", stale, nil) != nil, "stale overwrite")
	var groups []api.LineGroup
	must(t, op.Do(ctx, "GET", url, nil, &groups))
	expect(t, len(groups) == 1 && groups[0].Lines[0] == p.Line && groups[0].Name == saved.Name, "lost label")
	must(t, op.Do(ctx, "POST", url+"/"+saved.ID+"/remove", api.TemplateDelete{Version: saved.Version}, nil))
	must(t, f.svc.ReconcileRoutes(ctx))
	expect(t, slices.Equal(previousKeys, identities()), "agent or service certificate changed")
	expect(t, before == snapshot(), "migration or label changed identity, access, active path or usage")
	roundtrip(t, live, target, false)
	echoLine(t, user, p.Line)
}

func TestManualGroupPublication(t *testing.T) {
	ctx := t.Context()
	f, hosts := routeFixture(t, "landing-1")
	op, _ := f.staffAccount(t, "publishops", "ops")
	_, e := f.db.Exec(ctx, "INSERT INTO plans(id,name,device_limit,quota) VALUES('guest','体验',1,1024)")
	must(t, e)
	create := func(key, name, plan string) string {
		p := previewRoute(t, f, api.RouteInput{Key: key, Mode: "direct", Name: name, Exit: "landing-1", Plans: []string{plan}, Rate: 10000})
		stage(t, f, p)
		activation(t, f, hosts, p)
		return p.Line
	}
	a := create("group-public-001", "Singapore A", "test")
	b := create("group-public-002", "Singapore B", "guest")
	c := f.device(t)
	_, e = c.Login(ctx, mail, pass, "publication")
	must(t, e)
	read := func() api.Network { n, e := c.Network(ctx); must(t, e); return n }
	checkUnchanged := func(prev api.Network) {
		_, changed, e := c.NetworkIfChanged(ctx, prev.Version)
		must(t, e)
		expect(t, !changed, "unrelated edit invalidated client view")
	}
	initial := read()
	const url = "/v1/admin/line-groups"
	g := api.LineGroup{Name: "SG private", Lines: []string{a, b}, ClientName: "新加坡优选", Position: 1, Published: &api.GroupPublication{Name: "must not leak"}}
	save := func() {
		var v api.LineGroup
		must(t, op.Do(ctx, "POST", url+"/save", g, &v))
		g = v
	}
	save()
	expect(t, g.Published == nil, "draft promoted client snapshot")
	checkUnchanged(initial)
	path := url + "/" + g.ID + "/"
	preview := func(withdraw bool) api.GroupReview {
		var v api.GroupPreview
		in := api.GroupReview{Version: g.Version, Withdraw: withdraw}
		must(t, op.Do(ctx, "POST", path+"preview", in, &v))
		expect(t, len(v.Token) == 64 && len(v.Plans) > 1, "missing impact preview")
		in.Token = v.Token
		return in
	}
	publish := func(in api.GroupReview) error { return op.Do(ctx, "POST", path+"publish", in, nil) }
	first := preview(false)
	g.Name = "SG private changed"
	save()
	expect(t, publish(first) != nil, "published stale draft")
	checkUnchanged(initial)
	confirm := preview(false)
	must(t, publish(confirm))
	expect(t, publish(confirm) != nil, "replayed publish")
	refresh := func() {
		var list []api.LineGroup
		must(t, op.Do(ctx, "GET", url, nil, &list))
		g = list[0]
	}
	refresh()
	expect(t, g.Published != nil && g.Published.Version == g.Version, "snapshot version")
	expect(t, op.Do(ctx, "POST", path+"remove", api.TemplateDelete{Version: g.Version}, nil) != nil, "deleted live group")
	after := read()
	expect(t, len(after.Groups) == 1 && after.Groups[0].ID == g.ID && after.Groups[0].Name == "新加坡优选" && slices.Equal(after.Groups[0].Lines, []string{a}), "published draft expanded membership %+v", after.Groups)
	g.ClientName = "狮城"
	g.Lines = []string{b}
	save()
	checkUnchanged(after)
	bad := preview(false)
	_, e = f.db.Exec(ctx, "INSERT INTO plan_lines(plan_id,line_id) VALUES('test',$1)", b)
	must(t, e)
	expect(t, publish(bad) != nil, "changed plan impact bypassed preview")
	expect(t, len(read().Groups[0].Lines) == 2, "lost live publication on failure")
	must(t, publish(preview(false)))
	renamed := read()
	expect(t, len(renamed.Groups) == 1 && renamed.Groups[0].ID == g.ID && renamed.Groups[0].Name == "狮城" && slices.Equal(renamed.Groups[0].Lines, []string{b}), "lost stable ID on rename")
	var bindings api.PlanCoverage
	must(t, f.admin.Do(ctx, "GET", "/v1/admin/plans/test/lines", nil, &bindings))
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/plans/test/lines", api.PlanLinesChange{Revision: bindings.Revision, Remove: []string{b}}, nil))
	expect(t, len(read().Groups) == 0, "stale group survived revoke")
	expect(t, c.Do(ctx, "POST", "/v1/client/grants", api.RequestGrant{Line: b}, nil) != nil, "group minted unauthorized grant")
	refresh()
	must(t, publish(preview(true)))
	refresh()
	expect(t, g.Published == nil, "publication not withdrawn")
	must(t, op.Do(ctx, "POST", path+"remove", api.TemplateDelete{Version: g.Version}, nil))
	echoLine(t, c, a)
}
