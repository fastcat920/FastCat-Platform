package control_test

import (
	"encoding/json"
	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/terminal"
	"net"
	"strings"
	"testing"
	"time"
)

func TestGroupSwitchBoundaries(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t, time.Minute)
	target, _ := echo(t)
	f.node(t, target)
	sink, err := net.ListenPacket("udp", "127.0.0.1:0")
	must(t, err)
	defer sink.Close()
	add := func(id, name, addr string) {
		l := api.Line{ID: id, Name: name, Address: addr, ServerName: f.line.ServerName}
		must(t, f.admin.Do(ctx, "POST", "/v1/admin/lines", api.Provision{Line: l, Agent: "exit", Plan: "test"}, nil))
	}
	add("sgone", "SG1", f.line.Address)
	add("sgtwo", "SG2", f.line.Address)
	add("dark", "SG3", sink.LocalAddr().String())
	count := func(line string) int {
		var n int
		must(t, f.db.QueryRow(ctx, "SELECT count(*) FROM grants WHERE line_id=$1", line).Scan(&n))
		return n
	}
	group := func(name string, lines ...string) {
		_, err := f.db.Exec(ctx, `INSERT INTO line_groups(id,name,version,published) VALUES('sg','private',1,$1)
 ON CONFLICT (id) DO UPDATE SET published=excluded.published`, map[string]any{"name": name, "lines": append([]string{}, lines...), "position": 1})
		must(t, err)
	}
	group("Singapore", "sgone")
	cfg, _ := json.Marshal(map[string]any{"name": "group lab", "root": f.server.Certificate().Raw, "base": f.server.URL, "test_target": target})
	key := localKey{f.device(t).Key.(signer)}
	spawn := func(saved string) *terminal.Engine {
		e, err := terminal.New(string(cfg), key, saved)
		must(t, err)
		t.Cleanup(e.Close)
		return e
	}
	e := spawn("")
	request := func(op, body string) string { return e.Invoke(op, body) }
	verify := func(op, body, want string) {
		t.Helper()
		s := request(op, body)
		if !strings.Contains(s, want) {
			t.Fatalf("unexpected %s %s", op, s)
		}
	}
	b, _ := json.Marshal(api.Login{Email: mail, Password: pass})
	verify("login", string(b), `"logged":true`)
	verify("select", `{"line":"direct"}`, `"preferred_line":"direct"`)
	verify("connect", `{"mode":"probe"}`, `"line":"direct"`)
	verify("select", `{"group":"absent"}`, "group_empty")
	verify("status", "", `"line":"direct"`)
	verify("checkSelection", `{"group":"sg"}`, "Singapore")
	verify("status", "", `"line":"direct"`)
	verify("select", `{"group":"sg"}`, `"line":"sgone"`)
	verify("select", `{"group":"sg"}`, `"line":"sgone"`)
	group("新加坡", "sgone", "sgtwo")
	verify("networkSync", `{"force":true}`, "新加坡")
	verify("health", "", `"preferred_name":"新加坡"`)
	expect(t, count("sgone") == 1 && count("sgtwo") == 0, "same or renamed selection reconnected")
	group("新加坡", "sgtwo")
	verify("networkSync", `{"force":true}`, "新加坡")
	eventually(t, 4*time.Second, func() bool { return strings.Contains(request("health", ""), `"line":"sgtwo"`) })
	group("新加坡")
	verify("networkSync", `{"force":true}`, "changed")
	eventually(t, 4*time.Second, func() bool { return strings.Contains(request("health", ""), "group_empty") })
	verify("status", "", `"preferred_group":"sg"`)
	saved := e.SavedSession()
	e.Close()
	e = spawn(saved)
	verify("overview", "", "香港")
	verify("connect", `{"mode":"probe"}`, "group_empty")
	group("新加坡", "dark")
	verify("connect", `{"mode":"probe"}`, "group_unreachable")
	verify("status", "", `"preferred_group":"sg"`)
	expect(t, count("direct") == 1, "tried outside group")
	_, err = f.db.Exec(ctx, "UPDATE lines SET enabled=false WHERE id!='direct'")
	must(t, err)
	verify("select", "{}", `"preferred_group":""`)
	verify("connect", `{"mode":"probe"}`, `"line":"direct"`)
	verify("disconnect", "", `"connected":false`)
	expect(t, count("direct") == 2, "global choice ignored")
}
