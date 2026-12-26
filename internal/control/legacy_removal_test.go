package control_test

import (
	"errors"
	"sync"
	"testing"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/client"
)

func inspectOld(t *testing.T, c client.Client, resource string) api.LegacyRemoval {
	t.Helper()
	var p api.LegacyRemoval
	must(t, c.Do(t.Context(), "GET", "/v1/admin/"+resource+"/removal", nil, &p))
	expect(t, len(p.Digest) == 64 && p.ID != "", "missing confirmation for %s", resource)
	return p
}
func removeOld(t *testing.T, c client.Client, resource string, p api.LegacyRemoval) error {
	t.Helper()
	return c.Do(t.Context(), "POST", "/v1/admin/"+resource+"/remove", api.LegacyConfirmation{ID: p.ID, Digest: p.Digest}, nil)
}

func TestLegacyRemoval(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t, time.Minute)
	f.publish(t, "127.0.0.1:14102")
	ops, actor := f.staffAccount(t, "opsdelete", "ops")
	support, _ := f.staffAccount(t, "helpdelete", "support")
	user := f.device(t)
	_, e := user.Login(ctx, mail, pass, "review")
	must(t, e)
	g, e := user.Grant(ctx, "direct")
	must(t, e)
	post := func(in api.Usage) error { return f.remote.Do(ctx, "POST", "/v1/agent/usage", in, nil) }
	must(t, post(api.Usage{ID: "before", Grant: g.ID, Up: 100}))
	const agent = "agents/exit"
	const line = "lines/direct"
	check := func(sql string, args ...any) {
		t.Helper()
		var ok bool
		must(t, f.db.QueryRow(ctx, sql, args...).Scan(&ok))
		expect(t, ok, "invariant failed %s", sql)
	}
	p := inspectOld(t, ops, line)
	expect(t, len(p.Agents) == 1 && p.Agents[0].ID == "exit" && p.Plans == 1 && p.Enabled && p.Name == f.line.Name, "direct line review %+v", p)
	a := inspectOld(t, ops, agent)
	expect(t, len(a.Lines) == 1 && a.Lines[0].ID == "direct", "missing direct line without path")
	expect(t, errors.Is(removeOld(t, ops, agent, a), api.Error{Code: "legacy_in_use"}), "removed bound exit")
	expect(t, support.Do(ctx, "GET", "/v1/admin/"+line+"/removal", nil, nil) != nil && removeOld(t, support, line, p) != nil && removeOld(t, support, agent, a) != nil, "support could retire nodes")
	wrong := p
	wrong.ID = "different"
	expect(t, removeOld(t, ops, line, wrong) != nil, "wrong confirmation")
	wrong = p
	wrong.Digest = a.Digest
	expect(t, removeOld(t, ops, line, wrong) != nil, "wrong digest")
	cfg := api.LineSettings{Revision: p.Revision, Enabled: false, RateBP: 10000, Plans: []string{"test"}, Name: "旧直连"}
	update := func() error { return ops.Do(ctx, "POST", "/v1/admin/"+line+"/settings", cfg, nil) }
	expect(t, update() != nil, "disable sole line")
	expect(t, removeOld(t, ops, line, p) != nil, "remove sole line")
	f.backupLine(t, "test")
	must(t, update())
	expect(t, removeOld(t, ops, line, p) != nil, "stale confirmation")
	a = inspectOld(t, ops, agent)
	expect(t, len(a.Lines) == 1 && !a.Lines[0].Enabled && removeOld(t, ops, agent, a) != nil, "disabled lines must still block retirement")
	cfg.Enabled = true
	cfg.Revision++
	must(t, update())
	g, e = user.Grant(ctx, "direct")
	must(t, e)
	p = inspectOld(t, ops, line)
	must(t, removeOld(t, ops, line, p))
	check("SELECT NOT enabled AND retired_at IS NOT NULL AND NOT EXISTS(SELECT 1 FROM plan_lines WHERE line_id='direct') AND NOT EXISTS(SELECT 1 FROM grants WHERE line_id='direct' AND expires>extract(epoch from now())) FROM lines WHERE id='direct'")
	check("SELECT EXISTS(SELECT FROM audit_events WHERE target='direct' AND actor=$1 AND outcome='ok' AND action='POST /v1/admin/lines/{id}/remove')", actor.ID)
	cfg.Revision = p.Revision + 1
	expect(t, update() != nil, "restored line via settings")
	v := api.Provision{Line: f.line, Agent: "exit", Plan: "test"}
	v.Line.Name = cfg.Name
	expect(t, ops.Do(ctx, "POST", "/v1/admin/lines", v, nil) != nil, "restored deleted plan binding")
	expect(t, f.admin.Do(ctx, "POST", "/v1/admin/paths", api.Path{Line: "direct", Group: "direct", Agents: []string{"exit"}}, nil) != nil, "restored retired path")
	var inv api.NetworkInventory
	must(t, ops.Do(ctx, "GET", "/v1/admin/network", nil, &inv))
	expect(t, len(inv.Lines) == 1 && inv.Lines[0].ID == "backup", "deleted line in admin inventory")
	_, e = user.Grant(ctx, "direct")
	expect(t, e != nil, "deleted line grants access")
	network, e := user.Network(ctx)
	must(t, e)
	expect(t, len(network.Lines) == 1 && network.Lines[0].ID == "backup", "deleted line in client")
	// Delayed settlement is accepted once while the Agent still exists.
	late := api.Usage{ID: "late", Grant: g.ID, Down: 23}
	must(t, post(late))
	must(t, post(late))
	a = inspectOld(t, ops, agent)
	expect(t, len(a.Lines) == 0 && !a.Cloud, "still bound %+v", a)
	must(t, removeOld(t, ops, agent, a))
	expect(t, errors.Is(post(late), api.Error{Code: "unauthorized"}), "old service key still usable")
	expect(t, f.remote.Do(ctx, "GET", "/v1/agent/config", nil, nil) != nil, "retired Agent fetched config")
	must(t, f.svc.Migrate(ctx))
	check("SELECT NOT enabled AND retired_at IS NOT NULL AND secret_hash='' FROM agents WHERE id='exit'")
	check("SELECT sum(billed)=123 AND count(*)=2 FROM usage_batches")
	check("SELECT used=123 FROM accounts WHERE email=$1", mail)
	check("SELECT NOT EXISTS(SELECT FROM operational_hosts WHERE id='exit')")
	var hosts []api.Machine
	var fleet []api.FleetMember
	expect(t, errors.Is(ops.Do(ctx, "GET", "/v1/admin/machines", nil, &hosts), api.Error{Code: "unauthorized"}), "previous operations session survived migration")
	manager, _ := f.staffAccount(t, "migrationcheck", "manager")
	must(t, manager.Do(ctx, "GET", "/v1/admin/machines", nil, &hosts))
	must(t, manager.Do(ctx, "GET", "/v1/admin/fleet", nil, &fleet))
	for _, h := range hosts {
		expect(t, h.ID == "backup-agent", "retired host %s still listed", h.ID)
	}
	for _, h := range fleet {
		expect(t, h.ID == "backup-agent", "retired agent %s still listed", h.ID)
	}
	expect(t, f.admin.Do(ctx, "POST", "/v1/admin/agents", api.Agent{ID: "exit"}, nil) != nil, "reused identity")
}

func TestLegacyGuard(t *testing.T) {
	ctx := t.Context()
	f := machineLab(t)
	h := machineHost(t, f, "managed")
	_, e := f.db.Exec(ctx, `INSERT INTO agents(id,scope,secret_hash) VALUES('child','exit',''),('out','outlet','');
 INSERT INTO machine_services(agent_id,host_id,port,transport,enabled) VALUES('child','managed',30123,'udp',false);
 INSERT INTO lines(id,name,address,server_name,agent_id,enabled) VALUES('hostline','managed','localhost:30123','example.invalid','child',false);
 INSERT INTO revisions(agent_id,rev,spec) VALUES('exit',1,'{"role":"exit","outlets":{"o":{"peer":"out.outlet.agents.fastcat.invalid"}}}'),('exit',2,'{"role":"exit","outlets":null}');
 INSERT INTO agent_status(agent_id,applied,desired) VALUES('exit',1,2)`)
	must(t, e)
	f.publish(t, "localhost:30501")
	a := inspectOld(t, f.admin, "agents/out")
	expect(t, len(a.Peers) == 1 && a.Peers[0] == "exit" && removeOld(t, f.admin, "agents/out", a) != nil, "removed an applied outlet")
	for _, r := range []string{"agents/managed", "agents/child", "lines/hostline"} {
		expect(t, f.admin.Do(ctx, "GET", "/v1/admin/"+r+"/removal", nil, nil) != nil, "reviewed managed resource %s", r)
		expect(t, removeOld(t, f.admin, r, a) != nil, "deleted managed resource %s", r)
	}
	_, e = f.db.Exec(ctx, `UPDATE agent_status SET applied=desired WHERE agent_id='exit'`)
	must(t, e)
	a = inspectOld(t, f.admin, "agents/out")
	expect(t, len(a.Peers) == 0, "unrelated historical revision blocked cleanup")
	cloud := api.ResourceRequest{Key: "asset", Spec: api.ResourceSpec{Provider: "manual", Account: "ops", Kind: "host", Name: "asset", Value: "192.0.2.8", Region: "lab", Monthly: 300, External: "cloud-legacy", Expires: time.Now().Add(30 * 24 * time.Hour).Unix()}}
	var asset api.ResourceJob
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/cloud/preview", cloud, &asset))
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/cloud/confirm", api.Confirmation{ID: asset.ID, Seal: asset.Seal, Monthly: asset.Spec.Monthly}, &asset))
	link := func(id string) error {
		return f.admin.Do(ctx, "POST", "/v1/admin/cloud/link", api.ResourceLink{ID: asset.ID, Agent: id, Revision: asset.Revision}, &asset)
	}
	must(t, link("out"))
	expect(t, removeOld(t, f.admin, "agents/out", a) != nil, "removed after binding changed")
	a = inspectOld(t, f.admin, "agents/out")
	expect(t, a.Cloud && errors.Is(removeOld(t, f.admin, "agents/out", a), api.Error{Code: "machine_in_cloud"}), "removed cloud target")
	must(t, link(""))
	must(t, removeOld(t, f.admin, "agents/out", inspectOld(t, f.admin, "agents/out")))
	expect(t, link("out") != nil, "linked retired host")
	must(t, h.Sync(ctx))
}

func TestLegacyConcurrentRemoval(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t, time.Minute)
	f.publish(t, "localhost:1234")
	f.backupLine(t, "test")
	p := inspectOld(t, f.admin, "lines/direct")
	var wg sync.WaitGroup
	results := make(chan error, 4)
	for range 4 {
		wg.Go(func() { results <- removeOld(t, f.admin, "lines/direct", p) })
	}
	wg.Wait()
	close(results)
	success := 0
	for e := range results {
		if e == nil {
			success++
		} else if !errors.Is(e, api.Error{Code: "not_found"}) && !errors.Is(e, api.Error{Code: "conflict"}) {
			t.Fatal(e)
		}
	}
	expect(t, success == 1, "mutations %d", success)
	var version int
	must(t, f.db.QueryRow(ctx, "SELECT revision FROM lines WHERE id='direct'").Scan(&version))
	expect(t, version == int(p.Revision+1), "repeated mutation")
}
