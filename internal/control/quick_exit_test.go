package control_test

import (
	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/authority"
	"fastcat.local/platform/network/service"
	"fastcat.local/platform/sdk/client"
	"io"
	"net"
	"net/netip"
	"strconv"
	"testing"
	"time"
)

func TestQuickExit(t *testing.T) {
	t.Run("keep-direct", func(t *testing.T) { testSharedExit(t, false) })
	t.Run("keep-forward", func(t *testing.T) { testSharedExit(t, true) })
}

func testSharedExit(t *testing.T, removeDirect bool) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	ca, e := authority.New(secureRandom(32))
	must(t, e)
	f.svc.CA = ca
	var ticket api.Invitation
	body := map[string]any{"id": "hk-01", "name": "HK", "host": "node.example.invalid", "port": 30501, "plans": []string{"test"}, "rate_bp": 15000, "policy": map[string]string{"default": "direct"}}
	issue := func() error { return f.admin.Do(ctx, "POST", "/v1/admin/quick-exits", body, &ticket) }
	body["port"] = 80
	expect(t, issue() != nil, "privileged port")
	_, port, _ := net.SplitHostPort(free(t, "udp"))
	body["port"], e = strconv.Atoi(port)
	must(t, e)
	body["host"] = "127.0.0.1"
	expect(t, issue() != nil, "loopback")
	body["host"] = "node.example.invalid"
	must(t, issue())
	tok := ticket.Token
	expect(t, issue() != nil, "replaced active ticket")
	bootstrap := client.Client{Base: f.admin.Base, HTTP: f.admin.HTTP}
	bind := func() error { return service.Bind(ctx, bootstrap, t.TempDir(), tok) }
	dir := t.TempDir()
	must(t, service.Bind(ctx, bootstrap, dir, tok))
	expect(t, bind() != nil, "replayed ticket")
	var ok bool
	must(t, f.db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM lines l JOIN plan_lines p ON p.line_id=l.id JOIN path_hops h ON h.line_id=l.id JOIN revisions r ON r.agent_id=h.agent_id AND r.rev=h.revision WHERE l.id='hk-01' AND p.plan_id='test' AND l.rate_bp=15000 AND r.spec->>'listen'=$1 AND NOT EXISTS(SELECT 1 FROM available_lines WHERE id=l.id))`, "0.0.0.0:"+port).Scan(&ok))
	expect(t, ok, "line configuration")
	credentials, e := service.Load(dir)
	must(t, e)
	host, e := credentials.Runtime(dir, f.admin.HTTP)
	must(t, e)
	host.PermitLocal = []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}
	runner := service.Supervisor{Host: host}
	defer runner.Close()
	observation, e := runner.Reconcile(ctx)
	must(t, e)
	expect(t, observation.Healthy, "probe %+v", observation)
	// Resolve the example hostname to this isolated listener only for the test.
	_, e = f.db.Exec(ctx, "UPDATE lines SET address=$1 WHERE id='hk-01'", "127.0.0.1:"+port)
	must(t, e)
	user := f.device(t)
	_, e = user.Login(ctx, mail, pass, "quick-test")
	must(t, e)
	conn := client.Connection{API: user, Group: "hk-01", Timeout: 3 * time.Second}
	defer conn.Close()
	target, _ := echo(t)
	stream, e := conn.Open(ctx, "tcp", target)
	must(t, e)
	defer stream.Close()
	stream.SetDeadline(time.Now().Add(3 * time.Second))
	_, e = stream.Write([]byte("node"))
	must(t, e)
	buf := make([]byte, 4)
	_, e = io.ReadFull(stream, buf)
	must(t, e)
	expect(t, string(buf) == "node", "payload")
	must(t, f.db.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM available_lines WHERE id='hk-01')").Scan(&ok))
	expect(t, ok, "not available")
	body["id"] = "front-01"
	body["source"] = "hk-01"
	body["revision"] = 2
	_, frontPort, _ := net.SplitHostPort(free(t, "udp"))
	body["port"], e = strconv.Atoi(frontPort)
	must(t, e)
	frontIssue := func() error { return f.admin.Do(ctx, "POST", "/v1/admin/quick-fronts", body, &ticket) }
	expect(t, frontIssue() != nil, "stale source")
	body["revision"] = 1
	must(t, frontIssue())
	tok = ticket.Token
	frontDir := t.TempDir()
	must(t, service.Bind(ctx, bootstrap, frontDir, tok))
	expect(t, bind() != nil, "ticket replay")
	must(t, f.db.QueryRow(ctx, `SELECT count(*)=3 FROM path_hops h JOIN revisions r ON r.agent_id=h.agent_id AND r.rev=h.revision WHERE h.line_id IN ('hk-01','front-01') AND ((h.agent_id='hk-01' AND h.revision=2 AND r.spec->'policies'->'front-01'=r.spec->'policies'->'hk-01') OR (h.agent_id='front-01' AND r.spec->'endpoint'->>'address'=$1))`, "127.0.0.1:"+port).Scan(&ok))
	expect(t, ok, "front and original path bindings")
	stream.Close()
	conn.Close()
	observation, e = runner.Reconcile(ctx)
	must(t, e)
	expect(t, observation.Healthy, "exit reload %+v", observation)
	cred, e := service.Load(frontDir)
	must(t, e)
	edge, e := cred.Runtime(frontDir, f.admin.HTTP)
	must(t, e)
	edge.PermitLocal = host.PermitLocal
	proxy := service.Supervisor{Host: edge}
	defer proxy.Close()
	observation, e = proxy.Reconcile(ctx)
	must(t, e)
	expect(t, observation.Healthy, "front probe %+v", observation)
	_, e = f.db.Exec(ctx, "UPDATE lines SET address=$1 WHERE id='front-01'", "127.0.0.1:"+frontPort)
	must(t, e)
	for _, group := range []string{"front-01", "hk-01"} {
		c := client.Connection{API: user, Group: group, Timeout: 3 * time.Second}
		defer c.Close()
		out, _ := echo(t)
		st, e := c.Open(ctx, "tcp", out)
		must(t, e)
		defer st.Close()
		st.SetDeadline(time.Now().Add(3 * time.Second))
		_, e = st.Write([]byte("test"))
		must(t, e)
		_, e = io.ReadFull(st, buf)
		must(t, e)
		expect(t, string(buf) == "test", "forward %s", group)
	}
	// A single-role exit and its direct line have the same identifier.
	// Either line may be removed independently without redeploying the exit.
	a := inspectOld(t, f.admin, "agents/hk-01")
	expect(t, len(a.Lines) == 2 && removeOld(t, f.admin, "agents/hk-01", a) != nil, "shared exit was removed")
	if removeDirect {
		// A previously issued invitation cannot reattach a removed source.
		body["id"], body["revision"] = "waiting", 2
		must(t, frontIssue())
		tok = ticket.Token
		p := inspectOld(t, f.admin, "lines/hk-01")
		expect(t, len(p.Agents) == 1 && p.Agents[0].Shared, "missing shared exit in direct review")
		must(t, removeOld(t, f.admin, "lines/hk-01", p))
		expect(t, bind() != nil, "attached new front to a removed source")
		a = inspectOld(t, f.admin, "agents/hk-01")
		expect(t, len(a.Lines) == 1 && a.Lines[0].ID == "front-01" && removeOld(t, f.admin, "agents/hk-01", a) != nil, "exit still used by front")
		must(t, f.db.QueryRow(ctx, `SELECT (SELECT desired=2 FROM agent_status WHERE agent_id='hk-01')
		 AND NOT EXISTS(SELECT FROM agents WHERE id='waiting') AND NOT EXISTS(SELECT FROM available_lines WHERE id='hk-01')`).Scan(&ok))
		expect(t, ok, "late enrollment changed shared exit")
		echoLine(t, user, "front-01")
		return
	}
	p := inspectOld(t, f.admin, "lines/front-01")
	expect(t, len(p.Agents) == 2 && p.Agents[0].ID == "front-01" && !p.Agents[0].Shared && p.Agents[1].ID == "hk-01" && p.Agents[1].Shared, "incorrect shared path %+v", p)
	must(t, removeOld(t, f.admin, "lines/front-01", p))
	must(t, removeOld(t, f.admin, "agents/front-01", inspectOld(t, f.admin, "agents/front-01")))
	must(t, f.db.QueryRow(ctx, `SELECT NOT EXISTS(SELECT FROM line_paths WHERE line_id='front-01') AND NOT EXISTS(SELECT FROM path_hops WHERE line_id='front-01') AND EXISTS(SELECT FROM available_lines WHERE id='hk-01') AND (SELECT desired=2 FROM agent_status WHERE agent_id='hk-01')`).Scan(&ok))
	expect(t, ok, "shared exit changed or obsolete path retained")
	_, e = user.Grant(ctx, "front-01")
	expect(t, e != nil, "retired front still available")
	echoLine(t, user, "hk-01")
}
