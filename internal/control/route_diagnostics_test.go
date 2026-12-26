package control_test

import (
	"context"
	"crypto/x509"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/network/protocol"
)

func assertProbeStages(t *testing.T, r *api.RouteReport, branches, links int, internet string) {
	t.Helper()
	if r == nil || len(r.Entrances) != branches || len(r.Links) != links {
		t.Fatalf("incomplete report %+v", r)
	}
	for _, l := range r.Links {
		expect(t, l.From != "" && l.To != "" && l.From != l.To && l.State == "ok" && l.Seen != 0 && l.MS > 0, "bad link %+v", l)
	}
	for _, b := range r.Entrances {
		expect(t, b.State == "ok" && len(b.Checks) == 4, "missing entrance %+v", b)
		for i, k := range []string{"authorization", "transfer", "internet", "meter"} {
			check := b.Checks[i]
			state := "ok"
			if k == "internet" {
				state = internet
			}
			expect(t, check.Kind == k && check.State == state, "wrong %s at %s: %+v", k, b.ID, check)
			if k == "transfer" || k == "meter" {
				expect(t, check.Up == api.ProbeBytes && check.Down == api.ProbeBytes, "wrong echo/receipt %+v", check)
			}
		}
	}
}

func getDeploymentReport(t *testing.T, f *fixture, p api.RoutePlan) *api.RouteReport {
	t.Helper()
	var jobs []api.RouteJob
	must(t, f.admin.Do(t.Context(), "GET", "/v1/admin/routes", nil, &jobs))
	for _, j := range jobs {
		if j.ID == p.Input.Key {
			return j.Report
		}
	}
	t.Fatal("missing deployment report")
	return nil
}

func TestRouteProofAndIsolation(t *testing.T) {
	f, hosts := routeFixture(t, "exit-1", "front-1", "relay-1")
	ctx := t.Context()
	in := api.RouteInput{Key: "proof-diagnostic-01", Mode: "tunnel", Front: "front-1", Relay: "relay-1", Exit: "exit-1", Port: 41928, RelayPort: 35928, ExitPort: 30928, Name: "Tunnel", Rate: 20000, Plans: []string{"test"}}
	p := previewRoute(t, f, in)
	expect(t, p.Nodes[0].Port == in.Port && p.Nodes[1].Port == in.RelayPort && p.Nodes[2].Port == in.ExitPort, "custom ports lost")
	stage(t, f, p)
	activation(t, f, hosts, p)
	assertProbeStages(t, getDeploymentReport(t, f, p), 1, 2, "not_configured")
	path := "/v1/admin/routes/" + p.Input.Key + "/diagnose"
	for range 2 {
		var r api.RouteReport
		must(t, f.admin.Do(ctx, "POST", path, struct{}{}, &r))
		expect(t, r.Available && r.Job == in.Key && r.At > 0, "not available")
		assertProbeStages(t, &r, 1, 2, "not_configured")
		expect(t, r.Links[0].To == p.Nodes[1].ID && r.Links[1].To == p.Nodes[2].ID, "wrong segment")
	}
	var count int
	must(t, f.db.QueryRow(ctx, `SELECT (SELECT count(*) FROM grants)+(SELECT count(*) FROM usage_batches)+(SELECT count(*) FROM route_probe_receipts)+(SELECT count(*) FROM devices)+(SELECT coalesce(sum(used),0) FROM accounts)`).Scan(&count))
	expect(t, count == 0, "check consumed customer grant, device, traffic or orphaned a receipt")
	// A stale heartbeat must not contribute an old green segment.
	_, err := f.db.Exec(ctx, "UPDATE agent_status SET seen=now()-interval '40 seconds' WHERE agent_id=$1", p.Nodes[1].ID)
	must(t, err)
	var stale api.RouteReport
	must(t, f.admin.Do(ctx, "POST", path, struct{}{}, &stale))
	expect(t, !stale.Available && stale.Links[1].State == "offline" && stale.Links[1].MS == 0 && stale.Entrances[0].State == "ok", "stale sample presented as current: %+v", stale)
	_, err = f.db.Exec(ctx, "UPDATE agent_status SET runtime=runtime-'diagnostics' WHERE agent_id=$1", p.Nodes[2].ID)
	must(t, err)
	var old api.RouteReport
	must(t, f.admin.Do(ctx, "POST", path, struct{}{}, &old))
	for _, c := range old.Entrances[0].Checks {
		expect(t, c.State == "unsupported", "legacy reported successful checks")
	}
	for _, update := range []func(*api.RouteInput){
		func(v *api.RouteInput) { v.ExitPort = 65536 },
		func(v *api.RouteInput) { v.RelayPort = -1 },
		func(v *api.RouteInput) { v.Mode = "forward"; v.Relay = "" },
		func(v *api.RouteInput) { v.Mode = "direct"; v.Front = ""; v.Relay = ""; v.RelayPort = 0 },
	} {
		next := in
		update(&next)
		expect(t, errors.Is(f.admin.Do(ctx, "POST", "/v1/admin/routes/preview", next, nil), api.Error{Code: "invalid_input"}), "bad port combination accepted")
	}
}

func TestRouteMeterRecovery(t *testing.T) {
	f, hosts := routeFixture(t, "exit-1")
	ctx := t.Context()
	in := api.RouteInput{Key: "receipt-probe-retry", Mode: "direct", Exit: "exit-1", Name: "Receipt check", Rate: 10000, Plans: []string{"test"}}
	p := previewRoute(t, f, in)
	stage(t, f, p)
	m := hosts[0]
	must(t, m.Sync(ctx))
	exit := p.Nodes[0]
	waitService(t, f, exit.ID)
	// Block only the new test service's spool. Health and the QUIC echo still work.
	file := filepath.Join(m.Host.StateDir, "services", exit.ID, "usage")
	lock, err := os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	must(t, err)
	must(t, lock.Close())
	must(t, f.svc.ReconcileRoutes(ctx))
	assertJob(t, f, in.Key, "pending")
	r := getDeploymentReport(t, f, p)
	expect(t, r != nil && len(r.Entrances) == 1 && len(r.Entrances[0].Checks) == 4, "no staged probe")
	checks := r.Entrances[0].Checks
	expect(t, checks[0].State == "ok" && checks[1].State == "ok" && checks[3].State == "meter", "missing meter failure %+v", checks)
	var count int
	must(t, f.db.QueryRow(ctx, "SELECT count(*) FROM lines WHERE id=$1", p.Line).Scan(&count))
	expect(t, count == 0, "exposed line without a receipt")
	must(t, os.Remove(file))
	must(t, f.svc.ReconcileRoutes(ctx))
	assertJob(t, f, in.Key, "active")
	assertProbeStages(t, getDeploymentReport(t, f, p), 1, 0, "not_configured")
	// A signed probe cannot be used by another device, line, or service.
	roots := x509.NewCertPool()
	roots.AddCert(f.svc.CA.Root)
	client := f.device(t)
	key, err := client.Key.PublicKey()
	must(t, err)
	permit := api.ProbePermit{Agent: exit.ID, Line: p.Line, ID: strings.Repeat("b", 48), Key: api.Hash(key), Expires: time.Now().Add(api.ProbeLifetime).Unix()}
	for _, mismatch := range []func(*api.ProbePermit){
		func(p *api.ProbePermit) { p.Agent = "other-exit" },
		func(p *api.ProbePermit) { p.Line = "other-line" },
		func(p *api.ProbePermit) { p.Key = api.Hash([]byte("other-device")) },
	} {
		trial := permit
		mismatch(&trial)
		deadline, cancel := context.WithTimeout(ctx, 2*time.Second)
		c, e := protocol.Dial(deadline, exit.Address, api.AgentName(exit.ID, "exit"), roots, trial.Sign(f.svc.Key), client.Key)
		cancel()
		if c != nil {
			_ = c.CloseWithError(0, "done")
		}
		expect(t, errors.Is(e, protocol.ErrRejected), "accepted or failed to verify a mismatched permit: %v", e)
	}
}

func TestSingleOutletAndFailureReport(t *testing.T) {
	f, hosts := routeFixture(t, "exit-1", "outlet-1")
	ctx := t.Context()
	in := api.RouteInput{Key: "outlet-without-template", Mode: "direct", Exit: "exit-1", Name: "Dedicated outlet", Rate: 10000, Plans: []string{"test"}, Outlet: "exit-1"}
	expect(t, errors.Is(f.admin.Do(ctx, "POST", "/v1/admin/routes/preview", in, nil), api.Error{Code: "route_cycle"}), "self loop")
	in.Outlet = "outlet-1"
	in.Policy = "policy-1"
	expect(t, f.admin.Do(ctx, "POST", "/v1/admin/routes/preview", in, nil) != nil, "ambiguous egress")
	in.Policy = ""
	p := previewRoute(t, f, in)
	stage(t, f, p)
	activation(t, f, hosts, p)
	r := getDeploymentReport(t, f, p)
	assertProbeStages(t, r, 1, 1, "not_configured")
	expect(t, r.Links[0].To == p.Nodes[1].ID, "outlet missing")
	user := f.device(t)
	_, err := user.Login(ctx, mail, pass, "probe-user")
	must(t, err)
	echoLine(t, user, p.Line)
	// The old route must stay active when replacement fails.
	next := in
	next.Line = p.Line
	next.Revision = 1
	next.Key = "outlet-replacement-fails"
	other := previewRoute(t, f, next)
	stage(t, f, other)
	_, err = f.db.Exec(ctx, `UPDATE agent_status SET reason='listen',seen=now() WHERE agent_id=$1`, other.Nodes[0].ID)
	must(t, err)
	must(t, f.svc.ReconcileRoutes(ctx))
	assertJob(t, f, next.Key, "failed")
	failed := getDeploymentReport(t, f, other)
	expect(t, failed != nil && failed.Hops[0].State == "listen" && len(failed.Entrances) == 0, "failed report missing %+v", failed)
	assertJob(t, f, in.Key, "active")
	echoLine(t, user, p.Line)
	eventually(t, 4*time.Second, func() bool {
		var amount int64
		must(t, f.db.QueryRow(ctx, "SELECT COALESCE(sum(up+down),0) FROM usage_batches").Scan(&amount))
		return amount == 8
	})
}
