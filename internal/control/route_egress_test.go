package control_test

import (
	"fastcat.local/platform/api"
	"fastcat.local/platform/network/protocol"
	"fastcat.local/platform/sdk/client"
	"testing"
	"time"
)

func TestManagedEgressBatch(t *testing.T) {
	f, hosts := routeFixture(t, "exit-1", "outlet-1")
	ctx := t.Context()
	user := f.device(t)
	_, e := user.Login(ctx, mail, pass, "outlet-test")
	must(t, e)
	var saved api.EgressPolicy
	save := func(p api.EgressPolicy) error { return f.admin.Do(ctx, "POST", "/v1/admin/egress/save", p, &saved) }
	p := api.EgressPolicy{Name: "域名和网段", Default: "deny", Rules: []api.EgressRule{{Priority: 10, Prefix: "127.0.0.1/32", Action: "exit:unknown"}}}
	expect(t, save(p) != nil, "unregistered outlet")
	p.Rules[0].Action = "exit:outlet-1"
	p.Rules = append(p.Rules, api.EgressRule{Priority: 10, Domain: "video.example.invalid", Network: "tcp", From: 443, Action: "direct"})
	expect(t, save(p) != nil, "duplicate priority")
	p.Rules[1].Priority = 2
	p.DNS = "127.0.0.1:53"
	expect(t, save(p) != nil, "operator-private DNS")
	p.DNS = ""
	must(t, save(p))
	expect(t, saved.Rules[0].Priority == 2, "not sorted")
	input := api.RouteInput{Key: "egress-build-key-001", Mode: "direct", Exit: "outlet-1", Name: "东区", Rate: 10500, Plans: []string{"test"}, Policy: saved.ID}
	expect(t, f.admin.Do(ctx, "POST", "/v1/admin/routes/preview", input, nil) != nil, "cyclic route")
	input.Exit = "exit-1"
	input.Policy = ""
	batch := api.BatchRoutes{Key: "batch-egress-0001", Kind: "policy", Target: saved.ID}
	for _, name := range []string{"东区", "西区"} {
		input.Name = name
		r := previewRoute(t, f, input)
		stage(t, f, r)
		activation(t, f, hosts, r)
		batch.Lines = append(batch.Lines, api.RouteRef{ID: r.Line, Revision: 1})
		input.Key = "egress-build-key-002"
	}
	var plan api.BatchRoutesPlan
	preview := func() { t.Helper(); must(t, f.admin.Do(ctx, "POST", "/v1/admin/routes/batch/preview", batch, &plan)) }
	apply := func() error {
		return f.admin.Do(ctx, "POST", "/v1/admin/routes/batch/apply", api.BatchRoutesApproval{Input: plan.Input, Digest: plan.Digest}, nil)
	}
	preview()
	expect(t, len(plan.Plans) == 2 && plan.Plans[0].Nodes[0].Port != plan.Plans[1].Nodes[0].Port && plan.Plans[0].Nodes[1].Port != plan.Plans[1].Nodes[1].Port, "port collision")
	saved.Name = "已修改策略"
	must(t, save(saved))
	expect(t, apply() != nil, "stale approval applied")
	var pending int
	must(t, f.db.QueryRow(ctx, "SELECT count(*) FROM route_jobs WHERE state='pending'").Scan(&pending))
	expect(t, pending == 0, "partial job left")
	preview()
	must(t, apply())
	must(t, apply())
	expect(t, f.admin.Do(ctx, "POST", "/v1/admin/egress/"+saved.ID+"/remove", api.TemplateDelete{Version: saved.Version}, nil) != nil, "removed active policy")
	must(t, hosts[1].Sync(ctx))
	for _, r := range plan.Plans {
		waitService(t, f, r.Nodes[1].ID)
	}
	must(t, hosts[0].Sync(ctx))
	for _, r := range plan.Plans {
		waitService(t, f, r.Nodes[0].ID)
	}
	must(t, f.svc.ReconcileRoutes(ctx))
	for _, r := range plan.Plans {
		assertJob(t, f, r.Input.Key, "active")
	}
	nw, e := user.Network(ctx)
	must(t, e)
	roots, e := client.Trust(nw.Trust).Pool()
	must(t, e)
	picked, e := user.Choose(ctx, client.Members(nw, plan.Plans[0].Line), roots, "", 3*time.Second)
	must(t, e)
	defer picked.Close()
	tcp, udp := echo(t)
	roundtrip(t, picked.Conn, tcp, false)
	roundtrip(t, picked.Conn, udp, true)
	hosts[1].Close()
	stream, e := protocol.Open(ctx, picked.Conn, "tcp", tcp)
	if e == nil {
		stream.Close()
		t.Fatal("independent outlet silently bypassed")
	}
	eventually(t, 10*time.Second, func() bool {
		n, e := user.Network(ctx)
		return e == nil && len(client.Members(n, plan.Plans[0].Line)) == 0
	})
}

func TestBoardRouteActions(t *testing.T) {
	f := machineLab(t)
	ctx := t.Context()
	for _, b := range []api.BoardRoute{
		{Action: "block", Match: []string{"domain:example.invalid", "full:www.example.invalid", "keyword:example", "regexp:^cdn"}},
		{Action: "block_ip", Match: []string{"192.0.2.1", "2001:db8::/32"}},
		{Action: "block_port", Match: []string{"443", "8000-9000"}},
		{Action: "protocol", Match: []string{"TCP", "udp"}},
		{Action: "dns", Match: []string{"domain:example.org"}, Value: "1.1.1.1"},
		{Action: "route", Match: []string{"example.org"}, Value: `{"protocol":"freedom","settings":{}}`},
		{Action: "route_ip", Match: []string{"192.0.2.1"}, Value: `{"protocol":"blackhole"}`},
		{Action: "default_out", Value: `{"protocol":"freedom"}`},
		{Action: "block", Match: []string{"geosite:bbc"}},
	} {
		var saved api.EgressPolicy
		name := b.Action + b.Value
		if b.Action == "block" {
			name = b.Match[0]
		}
		must(t, f.admin.Do(ctx, "POST", "/v1/admin/egress/save", api.EgressPolicy{Name: name, Board: &b}, &saved))
		var list []api.EgressPolicy
		must(t, f.admin.Do(ctx, "GET", "/v1/admin/egress", nil, &list))
		got := list[len(list)-1]
		var sim struct {
			Action, Depends string
			Priority        int
		}
		target := "cdn.example.invalid"
		if b.Action == "block_ip" {
			target = "1.1.1.1"
		}
		params := map[string]any{"version": got.Version, "target": target, "network": "tcp", "port": 443}
		must(t, f.admin.Do(ctx, "POST", "/v1/admin/egress/"+got.ID+"/simulate", params, &sim))
		if b.Action == "block" && b.Match[0] == "geosite:bbc" {
			expect(t, sim.Depends == "geo", "guessed geo %+v", sim)
		}
		if b.Action == "block_port" || b.Action == "block" && len(b.Match) > 1 {
			expect(t, sim.Action == "deny" && sim.Priority > 0, "match %+v", sim)
		}
		expect(t, got.ID == saved.ID && got.Number > 0 && got.Board != nil && got.Board.Action == b.Action && len(got.Board.Match) == len(b.Match), "round trip")
		expect(t, got.Board.Unsupported == "", "draft status")
	}
}
