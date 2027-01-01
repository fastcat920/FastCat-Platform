package control_test

import (
	"context"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/netip"
	"testing"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/testenv"
	"fastcat.local/platform/network/policy"
	"fastcat.local/platform/network/service"
	"fastcat.local/platform/sdk/client"
)

func free(t *testing.T, network string) string {
	t.Helper()
	if network == "tcp" {
		l, e := net.Listen(network, "127.0.0.1:0")
		must(t, e)
		defer l.Close()
		return l.Addr().String()
	}
	p, e := net.ListenPacket(network, "127.0.0.1:0")
	must(t, e)
	defer p.Close()
	return p.LocalAddr().String()
}

// Keep the sockets open until the complete set has been allocated. On
// systems with ephemeral port reuse, two successive close/listen calls can
// otherwise generate a self-forwarding test deployment.
func reservePathPorts(t *testing.T) (string, string, string, string) {
	t.Helper()
	var a [3]string
	for i := range a {
		s, err := net.ListenPacket("udp", "127.0.0.1:0")
		must(t, err)
		defer s.Close()
		a[i] = s.LocalAddr().String()
	}
	for {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		must(t, err)
		defer l.Close()
		b := l.Addr().String()
		if b != a[0] && b != a[1] && b != a[2] {
			return a[0], a[1], a[2], b
		}
	}
}
func TestManagedPaths(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	tcp, udp := echo(t)
	exitAddr, frontAddr, secondAddr, bridgeAddr := reservePathPorts(t)
	const identity = "exit.test.invalid"
	engines := map[string]policy.Config{"direct": {Default: "direct"}, "tunnel": {Default: "direct"}}
	specs := map[string]service.Spec{
		"exit":   {Role: "exit", Listen: exitAddr, Policies: engines, ProbeName: identity, BytesPerSecond: 1},
		"first":  {Role: "front", Listen: frontAddr, ProbeName: identity, Endpoint: service.Endpoint{Address: exitAddr}},
		"bridge": {Role: "tunnel", Listen: bridgeAddr, ProbeName: identity, Endpoint: service.Endpoint{Address: exitAddr, Peer: "second.test.invalid"}},
		"second": {Role: "front", Listen: secondAddr, ProbeName: identity, Endpoint: service.Endpoint{Address: bridgeAddr, Peer: "bridge.test.invalid"}},
	}
	paths := []api.Path{{Line: "direct", Group: "auto", Agents: []string{"first", "exit"}}, {Line: "tunnel", Group: "auto", Agents: []string{"second", "bridge", "exit"}}}
	roots := x509.NewCertPool()
	runners := map[string]*service.Supervisor{}
	ids := []string{"exit", "bridge", "second", "first"}
	publish := func(id string, rev int64, spec service.Spec) error {
		raw, e := json.Marshal(spec)
		must(t, e)
		return f.admin.Do(ctx, "POST", "/v1/admin/deployments", api.Deployment{Agent: id, Revision: rev, Spec: raw}, nil)
	}
	ack := func(id string) api.Observation { o, e := runners[id].Reconcile(ctx); must(t, e); return o }
	for _, id := range ids {
		remote := f.remote
		if id != "exit" {
			var a api.Agent
			must(t, f.admin.Do(ctx, "POST", "/v1/admin/agents", api.Agent{ID: id}, &a))
			remote.Agent = id
			remote.Token = a.Secret
		}
		cert, _, e := testenv.Identity(id + ".test.invalid")
		must(t, e)
		roots.AddCert(cert.Leaf)
		h := &service.Host{Remote: remote, Role: specs[id].Role, Cert: cert, Roots: roots, Public: f.svc.Key.Public().(ed25519.PublicKey), StateDir: t.TempDir(), PermitLocal: []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}, Poll: 100 * time.Millisecond}
		r := &service.Supervisor{Host: h}
		runners[id] = r
		t.Cleanup(r.Close)
		if err := publish(id, 1, specs[id]); err != nil {
			t.Fatalf("publish %s (%s -> %s): %v", id, specs[id].Listen, specs[id].Endpoint.Address, err)
		}
		must(t, publish(id, 1, specs[id]))
	}
	for i, path := range paths {
		l := api.Line{ID: path.Line, Name: path.Line, Address: []string{frontAddr, secondAddr}[i], ServerName: identity}
		must(t, f.admin.Do(ctx, "POST", "/v1/admin/lines", api.Provision{Line: l, Plan: "test", Agent: "exit"}, nil))
		must(t, f.admin.Do(ctx, "POST", "/v1/admin/paths", path, nil))
	}
	c := f.device(t)
	_, e := c.Login(ctx, mail, pass, "user")
	must(t, e)
	nw, e := c.Network(ctx)
	must(t, e)
	expect(t, len(nw.Lines) == 0, "unready members served")
	for _, id := range ids {
		o := ack(id)
		expect(t, o.Healthy && o.Applied == 1, "agent %s unhealthy %+v", id, o)
	}
	nw, e = c.Network(ctx)
	must(t, e)
	candidates := client.Members(nw, "auto")
	expect(t, len(candidates) == 2, "missing group %v", nw)
	first, e := c.Connect(ctx, candidates[0], roots)
	must(t, e)
	defer first.CloseWithError(0, "done")
	second, e := c.Connect(ctx, candidates[1], roots)
	must(t, e)
	defer second.CloseWithError(0, "done")
	roundtrip(t, first, tcp, false)
	roundtrip(t, second, udp, true)
	// Two concurrent QUIC routes are still one device. Check the report
	// through a cached (304) deployment, not just the initial configuration.
	eventually(t, 8*time.Second, func() bool {
		landing := ack("exit")
		if !landing.Healthy {
			t.Log("waiting for landing heartbeat", landing.Reason)
		}
		return landing.Healthy
	})
	var verified []api.Device
	must(t, c.Do(ctx, "GET", "/v1/devices", nil, &verified))
	expect(t, len(verified) == 1 && verified[0].VPNState == "online", "missing live VPN device %+v", verified)
	for _, id := range []string{"first", "second"} {
		stats := runners[id].Stats()
		expect(t, stats.Up > 0 && stats.Down > 0, "inactive path %s %+v", id, stats)
		t.Log(id, "forward counters", stats)
	}
	// Deliberately make a new revision impossible to bind.
	conflict, e := net.ListenPacket("udp", "127.0.0.1:0")
	must(t, e)
	defer conflict.Close()
	broken := specs["first"]
	broken.Listen = conflict.LocalAddr().String()
	must(t, publish("first", 2, broken))
	expect(t, errors.Is(publish("first", 2, specs["first"]), api.Error{Code: "conflict"}), "revision overwritten")
	o := ack("first")
	expect(t, !o.Healthy && o.Desired == 2 && o.Applied == 1 && o.Reason == "rollback", "rollback %+v", o)
	t.Log("port collision", o)
	// Check the restored service, independent of admission for new grants.
	roundtrip(t, first, tcp, false)
	nw, e = c.Network(ctx)
	must(t, e)
	expect(t, len(nw.Lines) == 1 && nw.Lines[0].ID == "tunnel", "bad path kept")
	_, e = c.Grant(ctx, "direct")
	expect(t, errors.Is(e, api.Error{Code: "no_access"}), "grant for degraded path")
	selection, e := c.Choose(ctx, candidates, roots, tcp, 3*time.Second)
	must(t, e)
	expect(t, selection.Line.ID == "tunnel" && len(selection.Results) == 2, "wrong winner")
	t.Log("auto", selection.Line.ID, selection.Results)
	selection.Close()
	roundtrip(t, second, tcp, false)
	must(t, publish("first", 3, specs["first"]))
	o = ack("first")
	expect(t, o.Healthy && o.Applied == 3, "recover %+v", o)
	nw, e = c.Network(ctx)
	must(t, e)
	expect(t, len(nw.Lines) == 1, "stale path approved")
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/paths", paths[0], nil))
	nw, e = c.Network(ctx)
	must(t, e)
	expect(t, len(nw.Lines) == 2, "no recovery")
	_, e = f.db.Exec(ctx, "UPDATE agent_status SET seen=now()-interval '31 seconds' WHERE agent_id='bridge'")
	must(t, e)
	nw, e = c.Network(ctx)
	must(t, e)
	expect(t, len(nw.Lines) == 1 && nw.Lines[0].ID == "direct", "offline bridge routed")
	var fleet []api.FleetMember
	must(t, f.admin.Do(ctx, "GET", "/v1/admin/fleet", nil, &fleet))
	expect(t, len(fleet) == 4 && fleet[0].ID == "bridge" && !fleet[0].Healthy && fleet[0].Reason == "offline", "fleet disagree %+v", fleet)
	var details []api.PathHealth
	must(t, f.admin.Do(ctx, "GET", "/v1/admin/paths", nil, &details))
	expect(t, len(details) == 2 && details[0].Available && !details[1].Available && details[1].Hops[1].Agent == "bridge" && details[1].Hops[1].State == "offline", "diagnostics mismatch %+v", details)
	expect(t, ack("bridge").Healthy, "bridge failed to refresh")
	eventually(t, 6*time.Second, func() bool {
		var a api.Account
		must(t, c.Do(ctx, "GET", "/v1/account", nil, &a))
		return a.Used == 8*811
	})
	t.Log("two paths one meter", 8*811)
	// Lose one running entry without posting a health update. A fresh stream
	// should move to the other route while the stale entry is still advertised.
	group := client.Connection{API: c, Group: "auto", Roots: roots, Timeout: 550 * time.Millisecond}
	defer group.Close()
	chosen, e := group.Connect(ctx)
	must(t, e)
	agent := map[string]string{"direct": "first", "tunnel": "second"}[chosen.ID]
	runners[agent].Close()
	short, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	flow, e := group.Open(short, "tcp", tcp)
	must(t, e)
	defer flow.CancelRead(0)
	defer flow.Close()
	flow.SetDeadline(time.Now().Add(2 * time.Second))
	_, e = flow.Write([]byte("moved"))
	must(t, e)
	var got [5]byte
	_, e = io.ReadFull(flow, got[:])
	must(t, e)
	after, e := group.Connect(short)
	must(t, e)
	expect(t, string(got[:]) == "moved" && after.ID != chosen.ID, "lost active failover")
	t.Log("live failover", chosen.ID, "to", after.ID)
	expect(t, ack(agent).Healthy, "entry did not restart")

}
