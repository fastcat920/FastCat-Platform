package control_test

import (
	"sync"
	"testing"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/operations"
	"fastcat.local/platform/network/service"
	"fastcat.local/platform/sdk/client"
)

// A disabled host still owns its address until an operator confirms retirement.
// Its replacement must have a different identity. Never repurpose an old secret.
func TestMachineArchive(t *testing.T) {
	f := machineLab(t)
	ctx := t.Context()
	ops, _ := f.staffAccount(t, "opsarchive", "ops")
	desk, _ := f.staffAccount(t, "deskarchive", "support")
	host := machineHost(t, f, "draining")
	const base = "/v1/admin/machines/draining/"
	v := api.MachineInput{ID: "draining", Name: "draining", Address: "draining.example.invalid", Region: "HK"}
	ref := api.MachineArchive{Address: v.Address, Version: 1}
	post := func(endpoint string, in, out any) error { return ops.Do(ctx, "POST", "/v1/admin/"+endpoint, in, out) }
	remove := func() error { return ops.Do(ctx, "POST", base+"archive", ref, nil) }
	expect(t, remove() != nil, "archived an enabled server")
	expect(t, desk.Do(ctx, "GET", base+"onboarding", nil, nil) != nil, "support inspected join progress")
	var progress api.MachineOnboarding
	must(t, ops.Do(ctx, "GET", base+"onboarding", nil, &progress))
	expect(t, progress.State == "online", "missing host heartbeat")
	var pool api.FrontPool
	template := api.FrontPool{Name: "Main", Strategy: "fixed", Members: []api.FrontMember{{Machine: v.ID, Weight: 1}}}
	must(t, post("front-pools/save", template, &pool))
	policy := api.EgressPolicy{Name: "Main exit", Default: "direct", Rules: []api.EgressRule{{Priority: 1, Domain: "example.invalid", Action: "exit:" + v.ID}}}
	var saved api.EgressPolicy
	must(t, post("egress/save", policy, &saved))
	cloud := api.ResourceRequest{Key: "asset", Spec: api.ResourceSpec{Provider: "manual", Account: "ops", Kind: "host", Name: "asset", Value: "192.0.2.8", Region: "lab", Monthly: 300, External: "cloud-archive", Expires: time.Now().Add(30 * 24 * time.Hour).Unix()}}
	var asset api.ResourceJob
	must(t, post("cloud/preview", cloud, &asset))
	must(t, post("cloud/confirm", api.Confirmation{ID: asset.ID, Seal: asset.Seal, Monthly: asset.Spec.Monthly}, &asset))
	link := func(agent string) error {
		return post("cloud/link", api.ResourceLink{ID: asset.ID, Agent: agent, Revision: asset.Revision}, &asset)
	}
	must(t, link(v.ID))
	must(t, ops.Do(ctx, "POST", base+"change", api.MachineChange{MachineInput: v, Version: 1, Enabled: false}, nil))
	expect(t, remove() != nil, "accepted stale version")
	ref.Version = 2
	expect(t, remove() == (api.Error{Code: "machine_in_pool"}), "allowed group member removal")
	must(t, post("front-pools/"+pool.ID+"/remove", api.TemplateDelete{Version: pool.Version}, nil))
	expect(t, remove() == (api.Error{Code: "machine_in_policy"}), "allowed outlet rule removal")
	must(t, post("egress/"+saved.ID+"/remove", api.TemplateDelete{Version: saved.Version}, nil))
	expect(t, remove() == (api.Error{Code: "machine_in_cloud"}), "ignored active resource")
	must(t, link(""))
	ref.Address = "wrong.example.invalid"
	expect(t, remove() != nil, "accepted wrong address")
	ref.Address = v.Address
	expect(t, desk.Do(ctx, "POST", base+"archive", ref, nil) != nil, "support archived a server")
	retired := client.Client{Base: f.admin.Base, HTTP: f.admin.HTTP, Agent: "draining-child", Token: "dedicated-test-retired-service-token"}
	_, err := f.db.Exec(ctx, "INSERT INTO agents(id,scope,secret_hash) VALUES($1,'exit',$2)", retired.Agent, api.Hash([]byte(retired.Token)))
	must(t, err)
	_, err = f.db.Exec(ctx, "INSERT INTO machine_services(agent_id,host_id,port,transport,enabled) VALUES($1,$2,30501,'udp',false)", retired.Agent, v.ID)
	must(t, err)
	// Invalid input proves that the authenticated usage handler was reached.
	usage := func() error { return retired.Do(ctx, "POST", "/v1/agent/usage", api.Usage{}, nil) }
	expect(t, usage() == (api.Error{Code: "invalid_input"}), "blocked a disabled service from submitting pending usage")
	must(t, remove())
	must(t, remove())
	expect(t, host.Sync(ctx) != nil, "accepted a former server identity")
	expect(t, usage() == (api.Error{Code: "unauthorized"}), "accepted a former service identity for usage")
	expect(t, post("machines/draining/change", api.MachineChange{MachineInput: v, Version: 3, Enabled: true}, nil) != nil, "reused retired host")
	expect(t, post("front-pools/save", template, nil) != nil && post("egress/save", policy, nil) != nil && link(v.ID) != nil, "reused retired host in template")
	var list []api.Machine
	must(t, ops.Do(ctx, "GET", "/v1/admin/machines", nil, &list))
	for _, m := range list {
		expect(t, m.ID != v.ID, "retired machine stayed in inventory")
	}
	expect(t, post("machines/invite", v, nil) != nil, "reused former ID")
	v.ID = ""
	// Even simultaneous operators cannot reserve the same address twice.
	var wg sync.WaitGroup
	accepted := make(chan api.MachineTicket, 6)
	for range 6 {
		wg.Go(func() {
			var ticket api.MachineTicket
			if f.admin.Do(ctx, "POST", "/v1/admin/machines/invite", v, &ticket) == nil {
				accepted <- ticket
			}
		})
	}
	wg.Wait()
	expect(t, len(accepted) == 1, "expected one invitation, got %d", len(accepted))
	ticket := <-accepted
	expect(t, ticket.ID != "" && ticket.ID != "draining", "did not rotate identity")
	must(t, service.Bind(ctx, client.Client{HTTP: f.admin.HTTP, Base: f.admin.Base}, t.TempDir(), ticket.Token))
	must(t, ops.Do(ctx, "GET", "/v1/admin/machines/"+ticket.ID+"/onboarding", nil, &progress))
	expect(t, progress.State == "registered", "incorrect replacement state")
}

func TestOperationalHosts(t *testing.T) {
	f := machineLab(t)
	ctx := t.Context()
	observe := func(hosts, unhealthy int64, target string) {
		t.Helper()
		worker := operations.Worker{DB: f.db}
		must(t, worker.Observe(ctx, time.Now().Unix()))
		var counts api.OperationalCounts
		must(t, f.admin.Do(ctx, "GET", "/v1/admin/operational-counts", nil, &counts))
		expect(t, counts.Hosts == hosts && counts.Unhealthy == unhealthy, "expected %d/%d got %+v", unhealthy, hosts, counts)
		var v api.CloudOverview
		must(t, f.admin.Do(ctx, "GET", "/v1/admin/cloud", nil, &v))
		got := ""
		for _, a := range v.Alerts {
			if a.Kind == "agent" {
				got += a.Object
			}
		}
		expect(t, got == target, "wrong host alarm %s, expected %s", got, target)
	}
	// The fixture includes an unclassified legacy instance without status.
	observe(1, 1, "")
	h := machineHost(t, f, "main-host")
	observe(2, 1, "")
	_, e := f.db.Exec(ctx, `INSERT INTO agents(id,scope,secret_hash) VALUES('live-1','front',''),('live-2','exit',''),('old','exit','');
 INSERT INTO machine_services(agent_id,host_id,port,transport,enabled) VALUES('live-1','main-host',40501,'udp',true),('live-2','main-host',30501,'udp',true),('old','main-host',30502,'udp',false);
 INSERT INTO agent_status(agent_id,desired,applied,healthy,seen) VALUES('live-1',1,1,true,now()),('live-2',1,0,false,now())`)
	must(t, e)
	observe(2, 2, "main-host")
	_, e = f.db.Exec(ctx, "UPDATE agent_status SET healthy=true,applied=1 WHERE agent_id='live-2'")
	must(t, e)
	observe(2, 1, "")
	_, e = f.db.Exec(ctx, "UPDATE machines SET seen=now()-interval '60 seconds' WHERE id='main-host'")
	must(t, e)
	observe(2, 2, "main-host")
	must(t, h.Host.Remote.Do(ctx, "POST", "/v1/agent/heartbeat", api.MachineInfo{}, nil))
	observe(2, 1, "")
	v := api.MachineInput{ID: "main-host", Name: "Main", Address: "main-host.example.invalid"}
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/machines/main-host/change", api.MachineChange{MachineInput: v, Version: 1, Enabled: false}, nil))
	observe(1, 1, "")
	e = f.admin.Do(ctx, "POST", "/v1/admin/machines/main-host/archive", api.MachineArchive{Address: v.Address, Version: 2}, nil)
	expect(t, e == (api.Error{Code: "machine_in_use"}), "detached a server with services")
}
