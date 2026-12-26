package control_test

import (
	"testing"
	"time"

	"fastcat.local/platform/api"
)

func TestAgentDiagnostics(t *testing.T) {
	ctx := t.Context()
	f, hosts := routeFixture(t, "exit-1", "front-1")
	op, _ := f.staffAccount(t, "agentops", "ops")
	desk, _ := f.staffAccount(t, "agentdesk", "support")
	var samples []api.MachineSample
	data := "/v1/admin/machines/exit-1/samples"
	must(t, op.Do(ctx, "GET", data, nil, &samples))
	expect(t, len(samples) == 1 && samples[0].At > 0, "sample missing")
	expect(t, desk.Do(ctx, "GET", data, nil, nil) != nil, "support saw host metrics")
	_, e := f.db.Exec(ctx, "UPDATE machine_samples SET bucket=bucket-121 WHERE host_id='exit-1'")
	must(t, e)
	must(t, hosts[0].Sync(ctx))
	must(t, hosts[0].Sync(ctx))
	var count int
	must(t, f.db.QueryRow(ctx, "SELECT count(*) FROM machine_samples WHERE host_id='exit-1'").Scan(&count))
	expect(t, count == 2, "missing long-range samples")
	must(t, op.Do(ctx, "GET", data, nil, &samples))
	expect(t, len(samples) == 1, "two-hour view leaked old samples")
	for _, span := range []string{"1h", "24h", "7d", "30d"} {
		must(t, op.Do(ctx, "GET", data+"/"+span, nil, &samples))
		expect(t, len(samples) > 0 && len(samples) <= 2, "invalid time series")
		if span == "24h" {
			expect(t, len(samples) == 2, "missing samples over two hours old")
		}
	}
	expect(t, op.Do(ctx, "GET", data+"/100d", nil, nil) != nil, "invalid history window")
	expect(t, desk.Do(ctx, "GET", data+"/24h", nil, nil) != nil, "support saw resource history")
	_, e = f.db.Exec(ctx, "UPDATE machine_samples SET bucket=bucket-43201 WHERE host_id='exit-1'")
	must(t, e)
	must(t, hosts[0].Sync(ctx))
	must(t, f.db.QueryRow(ctx, "SELECT count(*) FROM machine_samples WHERE host_id='exit-1'").Scan(&count))
	expect(t, count == 1, "samples past retention")
	p := previewRoute(t, f, api.RouteInput{Key: "live-monitor-001", Mode: "forward", Front: "front-1", Name: "监控测试", Exit: "exit-1", Plans: []string{"test"}, Rate: 10000})
	stage(t, f, p)
	path := "/v1/admin/routes/" + p.Input.Key + "/diagnose"
	expect(t, op.Do(ctx, "POST", path, struct{}{}, nil) != nil, "staged probe")
	activation(t, f, hosts, p)
	var report api.RouteReport
	expect(t, desk.Do(ctx, "POST", path, struct{}{}, nil) != nil, "support could trigger probes")
	expect(t, op.Do(ctx, "POST", path, map[string]string{"address": "localhost:80"}, nil) != nil, "overrode probe endpoint")
	must(t, op.Do(ctx, "POST", path, struct{}{}, &report))
	expect(t, report.Available && len(report.Hops) == 2 && len(report.Entrances) == 1 && report.Entrances[0].State == "ok" && report.Entrances[0].MS > 0, "bad report %+v", report)
	assertProbeStages(t, &report, 1, 1, "not_configured")
	var machines []api.Machine
	must(t, op.Do(ctx, "GET", "/v1/admin/machines", nil, &machines))
	for _, m := range machines {
		if m.Legacy {
			continue
		}
		expect(t, len(m.Services) == 1 && m.Services[0].Stats != nil && m.Services[0].Stats.ProbeMS > 0 && m.Services[0].Seen > 0, "missing stats %+v", m.Services)
	}
	_, e = f.db.Exec(ctx, "UPDATE machines SET seen=now()-interval '40 seconds' WHERE id='front-1'")
	must(t, e)
	must(t, op.Do(ctx, "POST", path, struct{}{}, &report))
	expect(t, !report.Available && report.Hops[0].State == "host_offline" && report.Entrances[0].State == "ok", "did not separate stale heartbeat from public reachability")
	must(t, hosts[1].Sync(ctx))
	user := f.device(t)
	_, e = user.Login(ctx, mail, pass, "telemetry")
	must(t, e)
	echoLine(t, user, p.Line)
	next := p.Input
	next.Key = "live-monitor-002"
	next.Line = p.Line
	next.Revision = 1
	next.Mode = "direct"
	next.Front = ""
	r := previewRoute(t, f, next)
	stage(t, f, r)
	activation(t, f, hosts, r)
	must(t, hosts[0].Sync(ctx))
	eventually(t, 3*time.Second, func() bool {
		var b int64
		must(t, f.db.QueryRow(ctx, "SELECT coalesce(sum(up+down),0) FROM usage_batches WHERE agent_id=$1", p.Nodes[1].ID).Scan(&b))
		return b == 4
	})
}
