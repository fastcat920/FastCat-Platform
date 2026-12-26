package control_test

import (
	"context"
	"fastcat.local/platform/api"
	"fastcat.local/platform/network/service"
	"fastcat.local/platform/sdk/client"
	"io"
	"net"
	"testing"
	"time"
)

func routeFixture(t *testing.T, names ...string) (*fixture, []*service.Machine) {
	f := machineLab(t)
	// Schemas are per test, but fixtures for default port allocation need the
	// same loopback sockets even across separate go test / browser processes.
	// Hold the lock until all test Agent listeners have completed cleanup.
	ports, err := f.db.Begin(t.Context())
	must(t, err)
	t.Cleanup(func() { must(t, ports.Rollback(context.Background())) })
	_, err = ports.Exec(t.Context(), "SELECT pg_advisory_xact_lock(7731903,30501)")
	must(t, err)
	f.svc.Simulation = true
	var all []*service.Machine
	for _, name := range names {
		all = append(all, machineHost(t, f, name))
	}
	// Only the isolated fixture may target loopback. Use distinct local
	// addresses instead of "localhost.", which can require external DNS in
	// static Linux builds even when "localhost" is in /etc/hosts.
	local := []string{"127.0.0.1", "localhost", "::1", "::ffff:127.0.0.1"}
	if len(names) > len(local) {
		t.Fatal("missing local fixture address")
	}
	for i, name := range names {
		_, e := f.db.Exec(t.Context(), "UPDATE machines SET address=$1 WHERE id=$2", local[i], name)
		must(t, e)
	}
	return f, all
}
func previewRoute(t *testing.T, f *fixture, in api.RouteInput) api.RoutePlan {
	t.Helper()
	var plan api.RoutePlan
	must(t, f.admin.Do(t.Context(), "POST", "/v1/admin/routes/preview", in, &plan))
	expect(t, len(plan.Digest) == 64 && len(plan.Nodes) > 0, "empty plan")
	return plan
}
func stage(t *testing.T, f *fixture, p api.RoutePlan) api.RouteJob {
	t.Helper()
	var job api.RouteJob
	must(t, f.admin.Do(t.Context(), "POST", "/v1/admin/routes/apply", api.RouteApproval{Input: p.Input, Digest: p.Digest}, &job))
	return job
}
func activation(t *testing.T, f *fixture, hosts []*service.Machine, p api.RoutePlan) {
	t.Helper()
	ctx := t.Context()
	for i := len(p.Nodes) - 1; i >= 0; i-- {
		node := p.Nodes[i]
		for _, h := range hosts {
			if h.Host.Remote.Agent == node.Machine {
				must(t, h.Sync(ctx))
			}
		}
		waitService(t, f, node.ID)
	}
	must(t, f.svc.ReconcileRoutes(ctx))
	assertJob(t, f, p.Input.Key, "active")
}
func assertJob(t *testing.T, f *fixture, key, state string) {
	t.Helper()
	var jobs []api.RouteJob
	must(t, f.admin.Do(t.Context(), "GET", "/v1/admin/routes", nil, &jobs))
	for _, j := range jobs {
		if j.ID == key {
			expect(t, state == j.State, "job %s state %s (%s), expected %s", key, j.State, j.Reason, state)
			return
		}
	}
	t.Fatal("missing job")
}
func echoLine(t *testing.T, user client.Client, line string) {
	t.Helper()
	ctx := t.Context()

	conn := client.Connection{API: user, Line: line, Timeout: 3 * time.Second}
	defer conn.Close()
	target, _ := echo(t)
	stream, e := conn.Open(ctx, "tcp", target)
	must(t, e)
	defer stream.Close()
	stream.SetDeadline(time.Now().Add(4 * time.Second))
	_, e = stream.Write([]byte("ok"))
	must(t, e)
	buf := make([]byte, 2)
	_, e = io.ReadFull(stream, buf)
	must(t, e)
	expect(t, string(buf) == "ok", "wrong response")
}

func TestRouteLifecycle(t *testing.T) {
	f, hosts := routeFixture(t, "exit-1", "front-1")
	ctx := t.Context()
	user := f.device(t)
	_, err := user.Login(ctx, mail, pass, "route-client")
	must(t, err)
	in := api.RouteInput{Key: "build-test-00001", Mode: "direct", Name: "直连", Exit: "exit-1", Rate: 10000, Plans: []string{"test"}}
	p := previewRoute(t, f, in)
	expect(t, p.Nodes[0].Port == 30501, "default port")
	expect(t, f.admin.Do(ctx, "POST", "/v1/admin/routes/apply", api.RouteApproval{Input: in, Digest: api.Hash([]byte("changed"))}, nil) != nil, "tampering")
	stage(t, f, p)
	stage(t, f, p)
	var n int
	must(t, f.db.QueryRow(ctx, "SELECT count(*) FROM lines WHERE id=$1", p.Line).Scan(&n))
	expect(t, n == 0, "staged line exposed")
	activation(t, f, hosts, p)
	echoLine(t, user, p.Line)
	in.Line = p.Line
	in.Revision = 1
	in.Key = "build-test-00002"
	in.Port = 30501
	expect(t, f.admin.Do(ctx, "POST", "/v1/admin/routes/preview", in, nil) != nil, "port conflict accepted")
	in.Port = 0
	next := previewRoute(t, f, in)
	expect(t, next.Nodes[0].Port == 30502, "automatic listener selection")
	stage(t, f, next)
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/routes/"+in.Key+"/cancel", struct{}{}, nil))
	assertJob(t, f, in.Key, "cancelled")
	in.Key = "build-test-00003"
	failed := previewRoute(t, f, in)
	occupied, e := net.ListenPacket("udp", "0.0.0.0:30502")
	must(t, e)
	defer occupied.Close()
	stage(t, f, failed)
	must(t, hosts[0].Sync(ctx))
	eventually(t, 4*time.Second, func() bool {
		var reason string
		must(t, f.db.QueryRow(ctx, "SELECT reason FROM agent_status WHERE agent_id=$1", failed.Nodes[0].ID).Scan(&reason))
		return reason == "listen"
	})
	must(t, f.svc.ReconcileRoutes(ctx))
	assertJob(t, f, in.Key, "failed")
	assertJob(t, f, p.Input.Key, "active")
	echoLine(t, user, p.Line)
	occupied.Close()
	in.Key = "build-test-00004"
	in.Mode = "forward"
	in.Front = "front-1"
	next = previewRoute(t, f, in)
	stage(t, f, next)
	activation(t, f, hosts, next)
	assertJob(t, f, p.Input.Key, "retired")
	must(t, hosts[0].Sync(ctx))
	echoLine(t, user, p.Line)
	expect(t, f.admin.Do(ctx, "POST", "/v1/admin/routes/preview", in, nil) != nil, "stale revision")
}

func TestRouteArchive(t *testing.T) {
	f, hosts := routeFixture(t, "default-host")
	ctx := t.Context()
	in := api.RouteInput{Key: "archive-test-001", Name: "archive", Mode: "direct", Exit: "default-host", Plans: []string{"test"}, Rate: 10000}
	p := previewRoute(t, f, in)
	stage(t, f, p)
	activation(t, f, hosts, p)
	archive := func(rev int64) error {
		return f.admin.Do(ctx, "POST", "/v1/admin/routes/"+p.Input.Key+"/archive", api.RouteRef{ID: p.Line, Revision: rev}, nil)
	}
	expect(t, archive(1) != nil, "active line released")
	settings := func(enabled bool, rev int64) error {
		return f.admin.Do(ctx, "POST", "/v1/admin/lines/"+p.Line+"/settings", api.LineSettings{Name: in.Name, Enabled: enabled, RateBP: in.Rate, Plans: in.Plans, Revision: rev}, nil)
	}
	expect(t, settings(false, 1) != nil, "last managed line")
	f.backupLine(t, "test")
	must(t, settings(false, 1))
	expect(t, archive(1) != nil, "stale archive")
	must(t, archive(2))
	must(t, archive(2))
	must(t, hosts[0].Sync(ctx))
	assertJob(t, f, p.Input.Key, "retired")
	expect(t, settings(true, 3) != nil, "resurrected archived line")
	var inv api.NetworkInventory
	must(t, f.admin.Do(ctx, "GET", "/v1/admin/network", nil, &inv))
	for _, l := range inv.Lines {
		if l.ID == p.Line {
			t.Fatal("archived line editable")
		}
	}
	var historical, live int
	must(t, f.db.QueryRow(ctx, "SELECT count(*),count(*) FILTER(WHERE enabled) FROM machine_services WHERE job=$1", in.Key).Scan(&historical, &live))
	expect(t, historical == 1 && live == 0, "history or active reservations")
	in.Key = "archive-test-002"
	in.Port = p.Nodes[0].Port
	must(t, hosts[0].Sync(ctx))
	n := previewRoute(t, f, in)
	stage(t, f, n)
	activation(t, f, hosts, n)
	expect(t, n.Nodes[0].ID != p.Nodes[0].ID && n.Nodes[0].Port == in.Port, "service identity reused or port leaked")
}

// An old control plane wrote line_id as group_id for each managed line.
// The same authenticated list feeds overview, selection and conditional sync.
func TestManagedLineDisplay(t *testing.T) {
	f, hosts := routeFixture(t, "exit-1")
	ctx := t.Context()
	user := f.device(t)
	_, err := user.Login(ctx, mail, pass, "line-menu")
	must(t, err)
	p := previewRoute(t, f, api.RouteInput{Key: "line-display-test-01", Mode: "direct", Name: "新加坡专线", Exit: "exit-1", Rate: 10000, Plans: []string{"test"}})
	stage(t, f, p)
	activation(t, f, hosts, p)
	var group string
	must(t, f.db.QueryRow(ctx, "SELECT group_id FROM line_paths WHERE line_id=$1", p.Line).Scan(&group))
	expect(t, group == "", "new managed line registered a group")
	n, err := user.Network(ctx)
	must(t, err)
	expect(t, len(n.Groups) == 0 && len(n.Lines) == 1 && n.Lines[0].Name == p.Input.Name && n.Lines[0].ID == p.Line, "unexpected new line list")
	setGroup := func(g string) {
		_, e := f.db.Exec(ctx, "UPDATE line_paths SET group_id=$2 WHERE line_id=$1", p.Line, g)
		must(t, e)
	}
	setGroup(p.Line)
	legacy, err := user.Network(ctx)
	must(t, err)
	expect(t, legacy.Version == n.Version && len(legacy.Groups) == 0, "old self-group is still visible or changes the ETag")
	var overview struct{ Network api.Network }
	must(t, user.Do(ctx, "GET", "/v1/client/overview", nil, &overview))
	v := overview.Network
	expect(t, len(v.Lines) == 1 && v.Lines[0].ID == p.Line && v.Lines[0].Name == p.Input.Name && v.Lines[0].Address == "" && v.Version == n.Version && len(v.Groups) == 0, "overview differs from the selectable list")
	setGroup("asia")
	named, changed, err := user.NetworkIfChanged(ctx, legacy.Version)
	must(t, err)
	expect(t, changed && len(named.Groups) == 1 && named.Groups[0].ID == "asia" && len(named.Groups[0].Lines) == 1 && named.Groups[0].Lines[0] == p.Line, "genuine one-member group lost")
	setGroup(p.Line)
	restored, changed, err := user.NetworkIfChanged(ctx, named.Version)
	must(t, err)
	expect(t, changed && len(restored.Groups) == 0 && restored.Version == legacy.Version, "conditional refresh did not drop the alias")
	_, changed, err = user.NetworkIfChanged(ctx, restored.Version)
	must(t, err)
	expect(t, !changed, "stable list should return 304")
	conn := client.Connection{API: user, Group: p.Line, Timeout: 3 * time.Second}
	defer conn.Close()
	l, e := conn.Connect(ctx)
	must(t, e)
	expect(t, l.ID == p.Line, "stored alias changed the selected line")
}
