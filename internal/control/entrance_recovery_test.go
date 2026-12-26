package control_test

import (
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/client"
)

// Prove that an idle device repairs a black-holed UDP entrance even if
// control still advertises the old path. No call to Open, Health or Connect
// drives these transitions. Each successful recovery obtains a fresh grant.
func TestActiveEntranceRecovery(t *testing.T) {
	ctx := t.Context()
	f, hosts := routeFixture(t, "exit-1", "front-a", "front-b")
	_, err := f.db.Exec(ctx, `UPDATE machines SET info='{"ports":["udp/40501"]}' WHERE id='front-b'`)
	must(t, err)
	user := f.device(t)
	_, err = user.Login(ctx, mail, pass, "auto-repair")
	must(t, err)
	pool := savePool(t, f, api.FrontPool{Name: "恢复", Strategy: "failover", Members: []api.FrontMember{{Machine: "front-a", Weight: 1}, {Machine: "front-b", Weight: 1}}})
	p := previewRoute(t, f, api.RouteInput{Key: "entrance-repair-0001", Mode: "forward", Name: "双入口", Pool: pool.ID, Exit: "exit-1", Rate: 10000, Plans: []string{"test"}})
	stage(t, f, p)
	activation(t, f, hosts, p)
	count := func() int {
		var n int
		must(t, f.db.QueryRow(ctx, "SELECT count(*) FROM grants WHERE line_id=$1", p.Line).Scan(&n))
		return n
	}
	conn := &client.Connection{API: user, Line: p.Line, Timeout: 3 * time.Second}
	defer conn.Close()
	a, err := conn.Connect(ctx)
	must(t, err)
	expect(t, a.Address == p.Nodes[0].Address && count() == 1, "wrong initial address")
	conn.StartRecovery()
	conn.StartRecovery()
	check := func(changed bool) api.Network {
		n, ok, e := user.NetworkIfChanged(ctx, conn.Version())
		must(t, e)
		expect(t, changed == ok, "network change %v, want %v", ok, changed)
		return n
	}
	check(false)
	_, err = f.db.Exec(ctx, "UPDATE lines SET revision=revision+1 WHERE id=$1", p.Line)
	must(t, err)
	conn.ObserveNetwork(check(true))
	check(false)
	expect(t, !conn.Recovering() && count() == 1, "healthy path disrupted")
	hosts[1].Close()
	started := time.Now()
	recovered := func(target int, address string, within time.Duration) {
		t.Helper()
		eventually(t, within, func() bool { return count() >= target && !conn.Recovering() })
		live, e := conn.Health(ctx)
		must(t, e)
		expect(t, live.Address == address && live.ID == p.Line && count() == target, "wrong result %s, grants %d", live.Address, count())
		targetHost, _ := echo(t)
		stream, e := conn.Open(ctx, "tcp", targetHost)
		must(t, e)
		defer stream.Close()
		must(t, stream.SetDeadline(time.Now().Add(2*time.Second)))
		_, e = stream.Write([]byte("ok"))
		must(t, e)
		out := make([]byte, 2)
		_, e = io.ReadFull(stream, out)
		must(t, e)
		expect(t, string(out) == "ok", "failed after recovery")
	}
	recovered(2, p.Nodes[1].Address, 22*time.Second)
	t.Log("silent UDP loss repaired", time.Since(started))
	// Bring the primary back, then publish a snapshot where the spare has
	// been withdrawn. Requesting the new version must trigger re-selection.
	must(t, hosts[1].Sync(ctx))
	waitService(t, f, p.Nodes[0].ID)
	_, err = f.db.Exec(ctx, "UPDATE machines SET seen=now()-interval '40 seconds' WHERE id='front-b'")
	must(t, err)
	conn.ObserveNetwork(check(true))
	recovered(3, a.Address, 4*time.Second)
	_, err = f.db.Exec(ctx, "UPDATE machines SET seen=now()-interval '40 seconds' WHERE id='front-a'")
	must(t, err)
	conn.ObserveNetwork(check(true))
	eventually(t, 2*time.Second, func() bool { return conn.Recovering() && conn.Stats().Connections == 0 })
	_, err = conn.Health(ctx)
	must(t, err)
	_, err = f.db.Exec(ctx, "UPDATE machines SET seen=now() WHERE id='front-b'")
	must(t, err)
	recovered(4, p.Nodes[1].Address, 5*time.Second)
	conn.Close()
	expect(t, !conn.Recovering(), "restarted after disconnect")
}

func TestAutoRecoveryRace(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t, time.Minute)
	target, _ := echo(t)
	roots := f.node(t, target)
	u := f.device(t)
	_, err := u.Login(ctx, mail, pass, "automatic")
	must(t, err)
	c := &client.Connection{API: u, Roots: roots, Timeout: 5 * time.Second}
	defer c.Close()
	_, err = c.Connect(ctx)
	must(t, err)
	c.StartRecovery()
	// One candidate silently drops all datagrams, another is available.
	sink, err := net.ListenPacket("udp", "127.0.0.1:0")
	must(t, err)
	defer sink.Close()
	for name, address := range map[string]string{"blackhole": sink.LocalAddr().String(), "healthy": f.line.Address} {
		l := api.Line{ID: name, Name: name, Address: address, ServerName: f.line.ServerName}
		must(t, f.admin.Do(ctx, "POST", "/v1/admin/lines", api.Provision{Line: l, Agent: "exit", Plan: "test"}, nil))
	}
	_, err = f.db.Exec(ctx, "UPDATE lines SET enabled=false WHERE id=$1", f.line.ID)
	must(t, err)
	n, err := u.Network(ctx)
	must(t, err)
	expect(t, len(n.Lines) == 2, "bad network")
	start := time.Now()
	c.ObserveNetwork(n)
	eventually(t, 2500*time.Millisecond, func() bool { return !c.Recovering() })
	l, err := c.Health(ctx)
	must(t, err)
	expect(t, l.ID == "healthy", "no healthy winner")
	t.Log("previous entry withdrawn, another candidate silently unreachable", time.Since(start))
	// Revocation must stop the watcher. Never grant the grace period to
	// a device explicitly rejected by the server.
	_, err = f.db.Exec(ctx, "UPDATE sessions SET revoked=true")
	must(t, err)
	eventually(t, 3*time.Second, func() bool {
		_, e := c.Health(ctx)
		return errors.Is(e, api.Error{Code: "unauthorized"})
	})
	expect(t, !c.Recovering(), "continued after revocation")
}
