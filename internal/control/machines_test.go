package control_test

import (
	"encoding/json"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/authority"
	"fastcat.local/platform/network/policy"
	"fastcat.local/platform/network/service"
	"fastcat.local/platform/sdk/client"
)

func machineLab(t *testing.T) *fixture {
	f := newFixture(t, time.Minute)
	var err error
	f.svc.CA, err = authority.New(secureRandom(32))
	must(t, err)
	return f
}
func machineHost(t *testing.T, f *fixture, name string) *service.Machine {
	t.Helper()
	ctx := t.Context()
	var ticket api.MachineTicket
	in := api.MachineInput{ID: name, Name: name, Address: name + ".example.invalid", Region: "HK"}
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/machines/invite", in, &ticket))
	expect(t, ticket.ID == name && len(ticket.Token) == 48, "missing ticket")
	var nodes []api.Machine
	must(t, f.admin.Do(ctx, "GET", "/v1/admin/machines", nil, &nodes))
	pending := false
	for _, m := range nodes {
		if m.ID == name {
			pending = m.PendingUntil > 0 && !m.Online
		}
	}
	expect(t, pending, "pending registration")
	dir := t.TempDir()
	remote := client.Client{HTTP: f.admin.HTTP, Base: f.admin.Base}
	must(t, service.Bind(ctx, remote, dir, ticket.Token))
	expect(t, service.Bind(ctx, remote, t.TempDir(), ticket.Token) != nil, "replayed machine invitation")
	c, e := service.Load(dir)
	must(t, e)
	h, e := c.Runtime(dir, f.admin.HTTP)
	must(t, e)
	h.PermitLocal = []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}
	h.Poll = 80 * time.Millisecond
	m := &service.Machine{Host: h}
	t.Cleanup(m.Close)
	must(t, m.Sync(ctx))
	return m
}
func testSlot(t *testing.T, f *fixture, m *service.Machine, name string, spec service.Spec) {
	t.Helper()
	ctx := t.Context()
	_, raw, e := net.SplitHostPort(spec.Listen)
	must(t, e)
	port, e := strconv.Atoi(raw)
	must(t, e)
	proto := "udp"
	if spec.Role == "tunnel" || spec.Role == "outlet" {
		proto = "tcp"
	}
	_, e = f.db.Exec(ctx, "INSERT INTO agents(id,scope,secret_hash) VALUES($1,$2,'')", name, spec.Role)
	must(t, e)
	_, e = f.db.Exec(ctx, "INSERT INTO machine_services(agent_id,host_id,port,transport) VALUES($1,$2,$3,$4)", name, m.Host.Remote.Agent, port, proto)
	must(t, e)
	b, e := json.Marshal(spec)
	must(t, e)
	_, e = f.db.Exec(ctx, "INSERT INTO revisions(agent_id,rev,spec) VALUES($1,1,$2)", name, b)
	must(t, e)
	_, e = f.db.Exec(ctx, "INSERT INTO agent_status(agent_id,desired) VALUES($1,1)", name)
	must(t, e)
	must(t, m.Sync(ctx))
}
func waitService(t *testing.T, f *fixture, id string) {
	t.Helper()
	eventually(t, 12*time.Second, func() bool {
		var ready bool
		must(t, f.db.QueryRow(t.Context(), "SELECT healthy AND desired=applied FROM agent_status WHERE agent_id=$1", id).Scan(&ready))
		return ready
	})
}

func TestMachineIsolation(t *testing.T) {
	f := machineLab(t)
	ctx := t.Context()
	op, _ := f.staffAccount(t, "machineops", "ops")
	support, _ := f.staffAccount(t, "machinedesk", "support")
	expect(t, support.Do(ctx, "GET", "/v1/admin/machines", nil, nil) != nil, "support saw infrastructure")
	must(t, op.Do(ctx, "GET", "/v1/admin/machines", nil, nil))
	for _, host := range []string{"127.0.0.1", "example.invalid:80", "https://node", "10.0.0.5", "fake;cmd", "fe80::1"} {
		expect(t, op.Do(ctx, "POST", "/v1/admin/machines/invite", api.MachineInput{Name: "unsafe", Address: host}, nil) != nil, "accepted invalid address")
	}
	a, b := machineHost(t, f, "edge-a"), machineHost(t, f, "edge-b")
	dest := free(t, "udp")
	name := api.AgentName("target", "exit")
	testSlot(t, f, a, "target", service.Spec{Role: "exit", ProbeName: name, Listen: dest, Policies: map[string]policy.Config{"my-line": {Default: "direct"}}})
	waitService(t, f, "target")
	testSlot(t, f, a, "gateway", service.Spec{Role: "front", ProbeName: name, Listen: free(t, "udp"), Endpoint: service.Endpoint{Address: dest}})
	waitService(t, f, "gateway")
	expect(t, b.Host.Remote.Do(ctx, "POST", "/v1/agent/service-identity", api.ServiceClaim{ID: "target"}, nil) == (api.Error{Code: "forbidden"}), "foreign service claim")
	var ids []service.Credentials
	for _, id := range []string{"target", "gateway"} {
		path := filepath.Join(a.Host.StateDir, "services", id)
		c, e := service.Load(path)
		must(t, e)
		ids = append(ids, c)
		info, e := os.Stat(filepath.Join(path, "identity.json"))
		must(t, e)
		expect(t, c.Host.ID == id && info.Mode().Perm() == 0600, "wrong identity storage")
	}
	expect(t, string(ids[0].Key) != string(ids[1].Key) && ids[0].Host.Secret != ids[1].Host.Secret, "reused service identity")
	// An unrelated occupied listener must not restart either existing service.
	occupied, e := net.ListenPacket("udp", "127.0.0.1:0")
	must(t, e)
	defer occupied.Close()
	testSlot(t, f, a, "broken", service.Spec{Role: "front", ProbeName: name, Listen: occupied.LocalAddr().String(), Endpoint: service.Endpoint{Address: dest}})
	eventually(t, 3*time.Second, func() bool {
		var reason string
		must(t, f.db.QueryRow(ctx, "SELECT reason FROM agent_status WHERE agent_id='broken'").Scan(&reason))
		return reason == "listen"
	})
	var inventory []api.Machine
	must(t, f.admin.Do(ctx, "GET", "/v1/admin/machines", nil, &inventory))
	var match api.Machine
	for _, m := range inventory {
		if m.ID == "edge-a" {
			match = m
		}
	}
	expect(t, len(match.Services) == 3 && match.Online && match.Services[1].Healthy && match.Services[2].Healthy, "partial failure not isolated")
	changes := api.MachineChange{MachineInput: match.MachineInput, Version: match.Version, Enabled: false}
	changes.Name = "paused"
	path := "/v1/admin/machines/edge-a/change"
	must(t, op.Do(ctx, "POST", path, changes, nil))
	expect(t, op.Do(ctx, "POST", path, changes, nil) != nil, "stale change")
	must(t, a.Sync(ctx))
	sock, e := net.ListenPacket("udp", dest)
	must(t, e)
	sock.Close()
	child := client.Client{Base: f.admin.Base, HTTP: f.admin.HTTP, Agent: "target", Token: ids[0].Host.Secret}
	expect(t, child.Do(ctx, "GET", "/v1/agent/config", nil, nil) != nil, "disabled service still active")
	changes.Version++
	changes.Enabled = true
	must(t, op.Do(ctx, "POST", path, changes, nil))
	must(t, a.Sync(ctx))
	waitService(t, f, "target")
	waitService(t, f, "gateway")
}

func TestMachineUptime(t *testing.T) {
	f := machineLab(t)
	ctx := t.Context()
	machine := machineHost(t, f, "host-time")
	send := func(seconds int64) error {
		return machine.Host.Remote.Do(ctx, "POST", "/v1/agent/heartbeat", api.MachineInfo{OS: "linux", Arch: "arm64", Uptime: seconds}, &api.MachineLease{})
	}
	expect(t, send(-1) != nil, "accepted negative uptime")
	for _, seconds := range []int64{86430, 0} {
		must(t, send(seconds))
		var list []api.Machine
		must(t, f.admin.Do(ctx, "GET", "/v1/admin/machines", nil, &list))
		found := false
		for _, row := range list {
			if row.ID == "host-time" {
				found = true
				expect(t, row.Info.Uptime == seconds, "wrong uptime or old agent")
			}
		}
		expect(t, found, "host not listed")
	}
}
