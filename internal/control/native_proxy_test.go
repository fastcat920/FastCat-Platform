package control_test

import (
	"encoding/json"
	"fastcat.local/platform/api"
	"fastcat.local/platform/network/protocol"
	"fastcat.local/platform/sdk/client"
	"strings"
	"testing"
	"time"
)

func TestNativeProxyGroup(t *testing.T) {
	f, hosts := routeFixture(t, "exit-1")
	ctx := t.Context()
	var proxy struct {
		ID      string
		Version int64
	}
	raw := `{"tag":"test","protocol":"shadowsocks","settings":{"servers":[{"address":"ss.example.org","port":9443,"method":"chacha20-ietf-poly1305","password":"sample-password"}]}}`
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/proxies/save", map[string]any{"name": "sample", "import": raw}, &proxy))
	var list json.RawMessage
	must(t, f.admin.Do(ctx, "GET", "/v1/admin/proxies", nil, &list))
	expect(t, proxy.ID != "" && !strings.Contains(string(list), "sample-password"), "secret leaked")
	save := func(name string, b api.BoardRoute) api.EgressPolicy {
		var saved api.EgressPolicy
		must(t, f.admin.Do(ctx, "POST", "/v1/admin/egress/save", api.EgressPolicy{Name: name, Board: &b}, &saved))
		return saved
	}
	child := save("first", api.BoardRoute{Action: "route", Match: []string{"domain:example.org"}, Value: "proxy:" + proxy.ID})
	other := save("deny", api.BoardRoute{Action: "block", Match: []string{"domain:example.net"}})
	group := save("group", api.BoardRoute{Action: "group", Match: []string{child.ID, other.ID}})
	expect(t, hosts[0].Host.Remote.Do(ctx, "GET", "/v1/agent/egress/"+group.ID, nil, nil) != nil, "parent machine got credentials")
	expect(t, f.admin.Do(ctx, "POST", "/v1/admin/proxies/"+proxy.ID+"/remove", api.TemplateDelete{Version: 1}, nil) != nil, "removed referenced proxy")
	expect(t, f.admin.Do(ctx, "POST", "/v1/admin/egress/"+child.ID+"/remove", api.TemplateDelete{Version: 1}, nil) != nil, "removed group member")
	r := previewRoute(t, f, api.RouteInput{Key: "native-group-test-001", Mode: "direct", Exit: "exit-1", Name: "native", Rate: 10000, Plans: []string{"test"}, Policy: group.ID})
	data, _ := json.Marshal(r)
	expect(t, !strings.Contains(string(data), "sample-password"), "secret leaked to preview")
	stage(t, f, r)
	activation(t, f, hosts, r)
	user := f.device(t)
	_, err := user.Login(ctx, mail, pass, "native-snapshot")
	must(t, err)
	nw, err := user.Network(ctx)
	must(t, err)
	roots, err := client.Trust(nw.Trust).Pool()
	must(t, err)
	picked, err := user.Choose(ctx, client.Members(nw, r.Line), roots, "", 3*time.Second)
	must(t, err)
	defer picked.Close()
	tcp, _ := echo(t)
	roundtrip(t, picked.Conn, tcp, false)
	other.Board.Action = "block_ip"
	other.Board.Match = []string{"127.0.0.1"}
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/egress/save", other, nil))
	time.Sleep(31 * time.Second)
	if c, e := protocol.Open(ctx, picked.Conn, "tcp", tcp); e == nil {
		c.Close()
		t.Fatal("group change not applied")
	}
	if picked.Conn.Context().Err() != nil {
		t.Fatal("group update disconnected tunnel")
	}

}
func TestNativeImport(t *testing.T) {
	f := machineLab(t)
	ctx := t.Context()
	rows := []map[string]any{{"remarks": "one", "action": "route", "match": "domain:example.org\ngeosite:bbc", "action_value": map[string]any{"protocol": "socks", "settings": map[string]any{"servers": []any{map[string]any{"address": "example.net", "port": 1080}}}}}, {"remarks": "two", "action": "route", "match": []string{"example.com"}, "action_value": "invalid"}}
	var result struct{ Rules, Outlets int }
	save := func() error { return f.admin.Do(ctx, "POST", "/v1/admin/egress/import", rows, &result) }
	expect(t, save() != nil, "invalid batch accepted")
	var list []any
	must(t, f.admin.Do(ctx, "GET", "/v1/admin/proxies", nil, &list))
	expect(t, len(list) == 0, "partial import")
	rows[1]["action_value"] = rows[0]["action_value"]
	must(t, save())
	expect(t, result.Rules == 2 && result.Outlets == 1, "dedup")
}
