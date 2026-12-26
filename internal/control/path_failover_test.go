package control_test

import (
	"io"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/network/service"
	"fastcat.local/platform/sdk/client"
)

func forcePathCheck(t *testing.T, f *fixture, key string) {
	t.Helper()
	_, e := f.db.Exec(t.Context(), "UPDATE route_path_watch SET next_check=now()-interval '1 second' WHERE job=$1", key)
	must(t, e)
	must(t, f.svc.ReconcileRoutes(t.Context()))
}
func landingAgent(t *testing.T, f *fixture, m *service.Machine, id string) client.Client {
	t.Helper()
	dir := filepath.Join(m.Host.StateDir, "services", id)
	c, err := service.Load(dir)
	must(t, err)
	h, err := c.Runtime(dir, f.admin.HTTP)
	must(t, err)
	return h.Remote
}

func TestLandingFailoverAndBilling(t *testing.T) {
	ctx := t.Context()
	f, hosts := routeFixture(t, "exit-a", "exit-b")
	group := savePool(t, f, api.FrontPool{Name: "多落地", Strategy: "failover", Members: []api.FrontMember{{Machine: "exit-a", Weight: 1}, {Machine: "exit-b", Weight: 1}}})
	p := previewRoute(t, f, api.RouteInput{Key: "landing-over-0001", Name: "同一条线路", Mode: "direct", ExitPool: group.ID, Port: 30945, Rate: 12500, Plans: []string{"test"}})
	expect(t, len(p.Alternates) == 1 && p.Nodes[0].Machine == "exit-a" && p.Alternates[0].Nodes[0].Machine == "exit-b", "missing backup")
	stage(t, f, p)
	syncPaths(t, f, hosts, p)
	must(t, f.svc.ReconcileRoutes(ctx))
	assertJob(t, f, p.Input.Key, "active")
	first, second := p.Nodes[0], p.Alternates[0].Nodes[0]
	a := landingAgent(t, f, hosts[0], first.ID)
	b := landingAgent(t, f, hosts[1], second.ID)
	op, _ := f.staffAccount(t, "pathuser", "ops")
	desk, _ := f.staffAccount(t, "pathdesk", "support")
	path := "/v1/admin/routes/" + p.Input.Key + "/switch"
	status := func() api.PathSummary {
		var s api.PathSummary
		must(t, op.Do(ctx, "GET", "/v1/admin/routes/paths", nil, &s))
		return s
	}
	expect(t, desk.Do(ctx, "GET", "/v1/admin/routes/paths", nil, nil) != nil, "desk read operational checks")
	expect(t, desk.Do(ctx, "POST", path, api.RouteSwitch{Revision: 1, Rank: 1}, nil) != nil, "desk switched route")
	user := f.device(t)
	_, err := user.Login(ctx, mail, pass, "ha")
	must(t, err)
	conn := &client.Connection{API: user, Line: p.Line, Timeout: 3 * time.Second}
	defer conn.Close()
	orig, err := conn.Connect(ctx)
	must(t, err)
	expect(t, orig.ID == p.Line && orig.Address == first.Address && orig.Entrances == nil, "standby visible")
	conn.StartRecovery()
	initial := conn.Version()
	grantA, err := user.Grant(ctx, p.Line)
	must(t, err)
	// Only the post-switch landing should be grantable. A single lost
	// heartbeat or concurrent control replica is not enough to promote it.
	hosts[0].Close()
	_, err = f.db.Exec(ctx, "UPDATE machines SET seen=now()-interval '40 seconds' WHERE id='exit-a'")
	must(t, err)
	var wg sync.WaitGroup
	failures := make(chan error, 3)
	for range 3 {
		wg.Go(func() { failures <- f.svc.ReconcileRoutes(ctx) })
	}
	wg.Wait()
	close(failures)
	for e := range failures {
		must(t, e)
	}
	s := status()
	expect(t, len(s.Watches) == 1 && s.Watches[0].Failures == 1 && len(s.Events) == 0, "missing debounced check %+v", s)
	forcePathCheck(t, f, p.Input.Key)
	s = status()
	expect(t, len(s.Events) == 1 && s.Events[0].From == 0 && s.Events[0].To == 1 && s.Events[0].Line == p.Line, "no handover %+v", s)
	nw, changed, err := user.NetworkIfChanged(ctx, initial)
	must(t, err)
	expect(t, changed, "line version did not advance")
	conn.ObserveNetwork(nw)
	eventually(t, 12*time.Second, func() bool {
		line, e := conn.Health(ctx)
		return e == nil && line.ID == p.Line && line.Address == second.Address && line.ServerName != orig.ServerName
	})
	grantB, err := user.Grant(ctx, p.Line)
	must(t, err)
	var active int
	must(t, f.db.QueryRow(ctx, "SELECT count(*) FROM grants WHERE agent_id=$1 AND expires>extract(epoch FROM now())", first.ID).Scan(&active))
	expect(t, active == 0, "stale primary grants accepted")
	post := func(c client.Client, u api.Usage) error { return c.Do(ctx, "POST", "/v1/agent/usage", u, nil) }
	old := api.Usage{ID: "before-01", Grant: grantA.ID, Up: 2, Down: 1, Entrance: first.ID}
	fresh := api.Usage{ID: "after-01", Grant: grantB.ID, Up: 1, Entrance: second.ID}
	fake := old
	fake.Entrance = second.ID
	expect(t, post(a, fake) != nil && post(b, old) != nil, "cross-landing receipt accepted")
	// Out-of-order retries must not lose or double charge the fractional byte.
	for range 2 {
		must(t, post(b, fresh))
		must(t, post(a, old))
	}
	old.Down++
	expect(t, post(a, old) != nil, "conflicting duplicate accepted")
	var sum, billed, used int64
	must(t, f.db.QueryRow(ctx, `SELECT count(*),sum(up+down),sum(billed),(SELECT used FROM accounts WHERE email=$1) FROM usage_batches`, mail).Scan(&active, &sum, &billed, &used))
	expect(t, active == 2 && sum == 4 && billed == 5 && used == 5, "meter count %d sum %d billed %d account %d", active, sum, billed, used)
	target, _ := echo(t)
	stream, err := conn.Open(ctx, "tcp", target)
	must(t, err)
	must(t, stream.SetDeadline(time.Now().Add(3*time.Second)))
	_, err = stream.Write([]byte("recovered"))
	must(t, err)
	buf := make([]byte, 9)
	_, err = io.ReadFull(stream, buf)
	must(t, err)
	stream.Close()
	expect(t, string(buf) == "recovered", "new path failed")
	expect(t, op.Do(ctx, "POST", path, api.RouteSwitch{Revision: 2, Rank: 0}, nil) != nil, "switched to dead landing")
	must(t, hosts[0].Sync(ctx))
	waitService(t, f, first.ID)
	forcePathCheck(t, f, p.Input.Key)
	expect(t, len(status().Events) == 1, "working secondary preempted on primary recovery")
	expect(t, op.Do(ctx, "POST", path, api.RouteSwitch{Revision: 1, Rank: 0}, nil) != nil, "stale approval")
	must(t, op.Do(ctx, "POST", path, api.RouteSwitch{Revision: 2, Rank: 0}, nil))
	current := currentPath(t, f, p.Line, "active")
	expect(t, current.Rank == 0 && current.Nodes[0].ID == first.ID && current.Nodes[0].Port == 30945, "original path did not resume")
	must(t, post(b, fresh))
	var revision, rate int
	var plans []string
	must(t, f.db.QueryRow(ctx, "SELECT revision,rate_bp,ARRAY(SELECT plan_id FROM plan_lines WHERE line_id=l.id) FROM lines l WHERE id=$1", p.Line).Scan(&revision, &rate, &plans))
	expect(t, rate == 12500 && revision == 3 && len(plans) == 1 && plans[0] == "test", "changed plans or rate")
	echoLine(t, user, p.Line)
}

func TestLandingNoBackupAndRecovery(t *testing.T) {
	ctx := t.Context()
	f, hosts := routeFixture(t, "exit-a", "exit-b", "front-a")
	p := previewRoute(t, f, api.RouteInput{Key: "landing-over-0002", Name: "固定成员", Mode: "forward", Front: "front-a", ExitStrategy: "failover", ExitMembers: []api.FrontMember{{Machine: "exit-a", Weight: 1}, {Machine: "exit-b", Weight: 1}}, ExitPort: 30946, Rate: 10000, Plans: []string{"test"}})
	stage(t, f, p)
	syncPaths(t, f, hosts, p)
	must(t, f.svc.ReconcileRoutes(ctx))
	assertJob(t, f, p.Input.Key, "active")
	// Stop both real listeners. Leave their service health (and the front)
	// unchanged so that a stale green report cannot authorize a dead path.
	hosts[0].Close()
	hosts[1].Close()
	_, e := f.db.Exec(ctx, "UPDATE machines SET seen=now()-interval '40 seconds' WHERE id LIKE 'exit-%'")
	must(t, e)
	forcePathCheck(t, f, p.Input.Key)
	forcePathCheck(t, f, p.Input.Key)
	var reason string
	must(t, f.db.QueryRow(ctx, "SELECT reason FROM route_path_watch WHERE job=$1", p.Input.Key).Scan(&reason))
	expect(t, reason == "no_backup" && currentPath(t, f, p.Line, "active").Rank == 0, "unverified switch")
	user := f.device(t)
	_, e = user.Login(ctx, mail, pass, "restore")
	must(t, e)
	_, e = user.Grant(ctx, p.Line)
	expect(t, e != nil, "grant on unavailable route")
	_, e = f.db.Exec(ctx, "UPDATE machines SET seen=now() WHERE id LIKE 'exit-%'")
	must(t, e)
	forcePathCheck(t, f, p.Input.Key)
	_, e = user.Grant(ctx, p.Line)
	expect(t, e != nil && currentPath(t, f, p.Line, "active").Rank == 0, "heartbeat alone restored a dead route")
	_, e = f.db.Exec(ctx, "UPDATE machines SET seen=now()-interval '40 seconds' WHERE id='exit-a'")
	must(t, e)
	// An old healthy heartbeat may outlive a listener, and the independent
	// front only probes its destination every five seconds. Require a fresh
	// successful self-check from both services before expecting promotion.
	var after time.Time
	must(t, f.db.QueryRow(ctx, "SELECT clock_timestamp()").Scan(&after))
	must(t, hosts[1].Sync(ctx))
	eventually(t, 14*time.Second, func() bool {
		var fresh bool
		must(t, f.db.QueryRow(ctx, "SELECT count(*)=2 FROM managed_slots s JOIN agent_status a ON a.agent_id=s.agent_id WHERE s.job=$1 AND s.standby AND s.ready AND a.seen>$2", p.Input.Key, after).Scan(&fresh))
		return fresh
	})
	forcePathCheck(t, f, p.Input.Key)
	expect(t, currentPath(t, f, p.Line, "active").Rank == 1, "didn't recover after a standby returned")
	echoLine(t, user, p.Line)
}

// A failing entry must not migrate a working exit. Once the shared landing
// fails, both authorization and route selection use the surviving branch of
// the new path. The old and new entries must remain distinct in inventory.
func TestLandingWithPartialEntryFailure(t *testing.T) {
	ctx := t.Context()
	f, hosts := routeFixture(t, "exit-a", "exit-b", "front-a", "front-b")
	_, err := f.db.Exec(ctx, `UPDATE machines SET info='{"ports":["udp/40501","udp/40502"]}' WHERE id='front-b'`)
	must(t, err)
	pair := func(role string) []api.FrontMember {
		return []api.FrontMember{{Machine: role + "-a", Weight: 1}, {Machine: role + "-b", Weight: 1}}
	}
	p := previewRoute(t, f, api.RouteInput{Key: "landing-branch-0001", Name: "双入口双落地", Mode: "forward", Fronts: pair("front"), FrontStrategy: "failover", ExitMembers: pair("exit"), ExitStrategy: "failover", ExitPort: 30952, Rate: 10000, Plans: []string{"test"}})
	stage(t, f, p)
	syncPaths(t, f, hosts, p)
	must(t, f.svc.ReconcileRoutes(ctx))
	assertJob(t, f, p.Input.Key, "active")
	user := f.device(t)
	_, err = user.Login(ctx, mail, pass, "entries")
	must(t, err)
	offline := func(id string) {
		_, e := f.db.Exec(ctx, "UPDATE machines SET seen=now()-interval '40 seconds' WHERE id=$1", id)
		must(t, e)
	}
	check := func(want api.RouteNode, rank int) {
		t.Helper()
		current := currentPath(t, f, p.Line, "active")
		expect(t, current.Rank == rank, "unexpected landing after entry fault")
		nw, e := user.Network(ctx)
		must(t, e)
		var found bool
		for _, l := range nw.Lines {
			if l.ID == p.Line {
				found = l.Address == want.Address && l.Entrances == nil
			}
		}
		expect(t, found, "dead or standby branch exposed")
		grant, e := user.Grant(ctx, p.Line)
		must(t, e)
		var eligible []string
		must(t, f.db.QueryRow(ctx, "SELECT entry_ids FROM grants WHERE id=$1", grant.ID).Scan(&eligible))
		expect(t, len(eligible) == 1 && eligible[0] == want.ID, "entry authorization mismatch %v", eligible)
		var inventory []api.Machine
		must(t, f.admin.Do(ctx, "GET", "/v1/admin/machines", nil, &inventory))
		var standby int
		for _, m := range inventory {
			for _, s := range m.Services {
				if s.Standby {
					standby++
					expect(t, len(s.Lines) == 1 && s.Lines[0] == p.Input.Name, "missing standby line in inventory")
				}
			}
		}
		expect(t, standby == 3, "unexpected standby count %d", standby)
		echoLine(t, user, p.Line)
	}
	offline("front-a")
	forcePathCheck(t, f, p.Input.Key)
	forcePathCheck(t, f, p.Input.Key)
	check(p.Nodes[1], 0)
	offline("exit-a")
	forcePathCheck(t, f, p.Input.Key)
	forcePathCheck(t, f, p.Input.Key)
	check(p.Alternates[0].Nodes[1], 1)
}

func TestLandingPinnedWhileOutletGroupSyncs(t *testing.T) {
	ctx := t.Context()
	f, hosts := routeFixture(t, "exit-a", "exit-b", "outlet-a", "outlet-b")
	_, err := f.db.Exec(ctx, `UPDATE machines SET info='{"ports":["udp/30501","udp/30502"]}' WHERE id='exit-b';
 UPDATE machines SET info='{"ports":["tcp/45501","tcp/45502"]}' WHERE id='outlet-b'`)
	must(t, err)
	group := savePool(t, f, api.FrontPool{Name: "出口", Strategy: "failover", Members: []api.FrontMember{{Machine: "outlet-a", Weight: 1}, {Machine: "outlet-b", Weight: 1}}})
	p := previewRoute(t, f, api.RouteInput{Key: "landing-outlet-0001", Name: "多组联动", Mode: "direct", ExitMembers: []api.FrontMember{{Machine: "exit-a", Weight: 1}, {Machine: "exit-b", Weight: 1}}, ExitStrategy: "failover", OutletPool: group.ID, Rate: 10000, Plans: []string{"test"}})
	expect(t, len(p.Alternates) == 3, "missing path combinations")
	stage(t, f, p)
	syncPaths(t, f, hosts, p)
	must(t, f.svc.ReconcileRoutes(ctx))
	assertJob(t, f, p.Input.Key, "active")
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/routes/"+p.Input.Key+"/switch", api.RouteSwitch{Revision: 1, Rank: 1}, nil))
	before := currentPath(t, f, p.Line, "active")
	expect(t, before.Nodes[0].Machine == "exit-b" && before.Nodes[1].Machine == "outlet-a", "wrong selected path")
	group.Members[0], group.Members[1] = group.Members[1], group.Members[0]
	savePool(t, f, group)
	must(t, f.svc.ReconcileRoutes(ctx))
	after := currentPath(t, f, p.Line, "active")
	expect(t, after.Nodes[0].Machine == "exit-b" && after.Nodes[1].Machine == "outlet-b" && after.Nodes[0].ID == p.Alternates[2].Nodes[0].ID, "server group change preempted unrelated landing or rotated existing listener")
	user := f.device(t)
	_, err = user.Login(ctx, mail, pass, "groups")
	must(t, err)
	echoLine(t, user, p.Line)
}

// Heartbeats may stay green when only the public UDP path fails. Require
// two real probe failures, then rate limit further automatic switches.
func TestLandingProbeAndCooldown(t *testing.T) {
	ctx := t.Context()
	f, hosts := routeFixture(t, "exit-a", "exit-b")
	p := previewRoute(t, f, api.RouteInput{Key: "landing-probe-0001", Name: "探测复核", Mode: "direct", Port: 30963, ExitStrategy: "failover", ExitMembers: []api.FrontMember{{Machine: "exit-a", Weight: 1}, {Machine: "exit-b", Weight: 1}}, Rate: 10000, Plans: []string{"test"}})
	stage(t, f, p)
	syncPaths(t, f, hosts, p)
	must(t, f.svc.ReconcileRoutes(ctx))
	assertJob(t, f, p.Input.Key, "active")
	checks := func(wantRank int, wantWhy string, wantCount int) {
		t.Helper()
		var out api.PathSummary
		must(t, f.admin.Do(ctx, "GET", "/v1/admin/routes/paths", nil, &out))
		expect(t, len(out.Events) == wantCount && len(out.Watches) == 1 && out.Watches[0].Reason == wantWhy && currentPath(t, f, p.Line, "active").Rank == wantRank, "unexpected probe state %+v", out)
	}
	hosts[0].Close()
	forcePathCheck(t, f, p.Input.Key)
	checks(0, "public_probe", 0)
	forcePathCheck(t, f, p.Input.Key)
	checks(1, "", 1)
	// The stopped listener still has a green status in the database. Wait
	// for a new successful observation before using it as a backup.
	_, e := f.db.Exec(ctx, "UPDATE agent_status SET healthy=false WHERE agent_id=$1", p.Nodes[0].ID)
	must(t, e)
	must(t, hosts[0].Sync(ctx))
	waitService(t, f, p.Nodes[0].ID)
	fail := func(name string) {
		t.Helper()
		_, e := f.db.Exec(ctx, "UPDATE machines SET seen=CASE WHEN id=$1 THEN now()-interval '40 seconds' ELSE now() END", name)
		must(t, e)
		forcePathCheck(t, f, p.Input.Key)
		forcePathCheck(t, f, p.Input.Key)
	}
	fail("exit-b")
	checks(0, "", 2)
	fail("exit-a")
	checks(0, "cooldown", 2)
	// Operator verification may explicitly select a healthy alternate.
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/routes/"+p.Input.Key+"/switch", api.RouteSwitch{Revision: 3, Rank: 1}, nil))
	checks(1, "", 3)
	var count int
	must(t, f.db.QueryRow(ctx, "SELECT count(*) FROM usage_batches").Scan(&count))
	expect(t, count == 0, "diagnostics consumed billable usage")
}

func TestLandingStandbyFailureReport(t *testing.T) {
	ctx := t.Context()
	f, _ := routeFixture(t, "exit-a", "exit-b")
	p := previewRoute(t, f, api.RouteInput{Key: "landing-report-001", Name: "备用故障", Mode: "direct", Port: 30966, ExitStrategy: "failover", ExitMembers: []api.FrontMember{{Machine: "exit-a", Weight: 1}, {Machine: "exit-b", Weight: 1}}, Rate: 10000, Plans: []string{"test"}})
	stage(t, f, p)
	spare := p.Alternates[0].Nodes[0]
	_, err := f.db.Exec(ctx, "UPDATE agent_status SET reason='listen',seen=now() WHERE agent_id=$1", spare.ID)
	must(t, err)
	must(t, f.svc.ReconcileRoutes(ctx))
	assertJob(t, f, p.Input.Key, "failed")
	report := getDeploymentReport(t, f, p)
	expect(t, report != nil && len(report.Hops) == 1 && report.Hops[0].Agent == spare.ID && report.Hops[0].State == "listen" && len(report.Entrances) == 0, "lost failed standby diagnostic %+v", report)
	var clean bool
	must(t, f.db.QueryRow(ctx, "SELECT NOT EXISTS(SELECT 1 FROM lines WHERE id=$1) AND NOT EXISTS(SELECT 1 FROM machine_services WHERE job=$2 AND enabled) AND NOT EXISTS(SELECT 1 FROM route_path_watch WHERE job=$2)", p.Line, p.Input.Key).Scan(&clean))
	expect(t, clean, "failed deployment published or retained listeners")
}
