package control_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"fastcat.local/platform/internal/control"
)

const legacyPath = "/v1/admin/legacy-nodes"

type nodeLab struct {
	t             *testing.T
	f             *fixture
	source, group string
}

func newNodeLab(t *testing.T) (nodeLab, string) {
	f, x, credential := fcNodeFixture(t)
	lab := nodeLab{t: t, f: f, source: x.Source}
	must(t, f.db.QueryRow(t.Context(), "SELECT group_id FROM fcboard_groups WHERE source=$1 AND legacy_id=8", x.Source).Scan(&lab.group))
	return lab, credential
}
func (l nodeLab) write(req map[string]any, fail bool) int64 {
	l.t.Helper()
	req["source"] = l.source
	var out struct {
		ID int64 `json:"id"`
	}
	e := l.f.admin.Do(l.t.Context(), "POST", legacyPath, req, &out)
	if fail {
		if e == nil {
			l.t.Fatal("unexpected successful", req["action"])
		}
	} else {
		must(l.t, e)
	}
	return out.ID
}
func (l nodeLab) action(id, revision int64, action string, fail bool) {
	l.t.Helper()
	l.write(map[string]any{"action": action, "node": map[string]int64{"id": id}, "revision": revision}, fail)
}
func (l nodeLab) list() []byte {
	l.t.Helper()
	var out json.RawMessage
	must(l.t, l.f.admin.Do(l.t.Context(), "GET", legacyPath, nil, &out))
	return out
}
func legacyDraft(name, kind, proto string) control.FCBoardNode {
	n := fcNode(0, 8)
	n.Kind = kind
	n.Protocol = proto
	n.Name = name
	n.Enabled = false
	n.Visibility = "all"
	n.Policies = []control.FCBoardPolicy{}
	n.Options = &control.FCBoardOptions{ServerPort: 4567, Cert: "file"}
	return n
}

func TestFCBoardLegacyNodesUpgrade(t *testing.T) {
	l, _ := newNodeLab(t)
	ctx := t.Context()
	// Simulate the original mandatory snapshot FK in this disposable database.
	_, e := l.f.db.Exec(ctx, `UPDATE fcboard_nodes SET import_source=NULL;
	 ALTER TABLE fcboard_nodes ADD CONSTRAINT fcboard_nodes_source_fkey FOREIGN KEY(source) REFERENCES fcboard_import(source)`)
	must(t, e)
	must(t, l.f.svc.Migrate(ctx))
	before := l.list()
	countFC(t, l.f, "SELECT count(*) FROM fcboard_nodes WHERE import_source=source AND enabled AND revision=1", 2)
	draft := legacyDraft("Before second import", "v2node", "fcn-v4")
	must(t, l.f.admin.Do(ctx, "POST", legacyPath, map[string]any{"action": "save", "source": "second", "node": draft}, nil))
	must(t, l.f.svc.Migrate(ctx))
	countFC(t, l.f, "SELECT count(*) FROM fcboard_nodes WHERE import_source IS NULL AND NOT enabled AND source='second'", 1)
	countFC(t, l.f, "SELECT count(*) FROM fcboard_node_groups", 2)
	countFC(t, l.f, "SELECT count(*) FROM fcboard_barriers", 2)
	after := l.list()
	if !bytes.Contains(before, []byte("Example")) || !bytes.Contains(after, []byte("Before second import")) || !bytes.Contains(after, []byte("Example")) {
		t.Fatal("catalog after upgrade")
	}
}

func TestFCBoardLegacyNodesLifecycle(t *testing.T) {
	l, _ := newNodeLab(t)
	f := l.f
	var initial struct {
		Nodes []struct {
			Number   int64    `json:"number"`
			Revision int64    `json:"revision"`
			Access   []string `json:"access"`
		} `json:"nodes"`
	}
	must(t, json.Unmarshal(l.list(), &initial))
	if len(initial.Nodes) != 2 || initial.Nodes[0].Number != 71 || initial.Nodes[0].Revision != 1 || initial.Nodes[0].Access[0] != l.group {
		t.Fatal("missing imported metadata")
	}
	key := strings.Repeat("isolated-node-key", 2)
	secret := "server-only-secret"
	n := legacyDraft("Hidden parent", "v2node", "fcn-v4")
	n.Hidden = true
	create := map[string]any{"action": "save", "node": n, "number": 81, "token": key, "private": map[string]any{"tls_settings": map[string]string{"key_file": secret}}}
	id := l.write(create, false)
	if id != 81 {
		t.Fatal(id)
	}
	l.write(create, true)
	l.action(id, 1, "toggle", false)
	l.action(id, 1, "toggle", true)
	q := "?node_type=v2node&node_id=81&token=" + key
	st, cfg := fcRequest(t, f, "GET", "server/UniProxy/config"+q, "", "")
	if st != 200 || !bytes.Contains(cfg, []byte(secret)) || !bytes.Contains(cfg, []byte(`"server_port":4567`)) {
		t.Fatal("node server settings", st)
	}
	roster := func(eligible bool) {
		t.Helper()
		st, data := fcRequest(t, f, "GET", "server/UniProxy/user"+q, "", "")
		if st != 200 || bytes.Count(data, []byte(`"id":123`)) != map[bool]int{true: 1, false: 0}[eligible] {
			t.Fatal("unexpected parent grants", st, eligible)
		}
	}
	roster(false)
	child := legacyDraft("Shanghai entry", "v2node", "fcn-v4")
	child.Parent = id
	create = map[string]any{"action": "save", "node": child, "access": []string{l.group}}
	c := l.write(create, false)
	l.action(c, 1, "toggle", false)
	roster(true)
	child.Name = "Second entry"
	create["node"] = child
	c2 := l.write(create, false)
	l.action(c2, 1, "toggle", false)
	roster(true)
	l.action(id, 2, "remove", true)
	l.action(id, 2, "toggle", false)
	roster(false)
	l.action(id, 3, "toggle", false)
	roster(true)
	data := l.list()
	if bytes.Contains(data, []byte(secret)) || bytes.Contains(data, []byte(key)) || !bytes.Contains(data, []byte(`"private":true`)) {
		t.Fatal("credential isolation")
	}
	countFC(t, f, "SELECT count(*) FROM fcboard_node_contact WHERE legacy_id=81 AND last_config>0 AND last_users>0", 1)
	countFC(t, f, "SELECT count(*) FROM fcboard_admissions WHERE legacy_id=81", 1)
	l.action(c, 2, "remove", false)
	l.action(c2, 2, "remove", false)
	roster(false)
	l.action(id, 4, "remove", false)
	roster(false)
	if bytes.Contains(l.list(), []byte("Hidden parent")) {
		t.Fatal("retired node remains")
	}
	countFC(t, f, "SELECT count(*) FROM fcboard_nodes WHERE retired_at>0 AND sealed IS NULL", 3)
}

func TestFCBoardLegacyNodesParentMeter(t *testing.T) {
	l, _ := newNodeLab(t)
	reserved := legacyDraft("Example｜主入口", "vmess", "vmess")
	l.write(map[string]any{"action": "save", "node": reserved}, true)
	var parent control.FCBoardNode
	must(t, l.f.db.QueryRow(t.Context(), "SELECT definition FROM fcboard_nodes WHERE legacy_id=71").Scan(&parent))
	parent.Hidden = true
	parent.Rate = 20000
	l.write(map[string]any{"action": "save", "node": parent, "revision": 1}, false)
	child := legacyDraft("Group eight", "v2node", "fcn-v4")
	child.Parent = 71
	child.Rate = 50000
	id := l.write(map[string]any{"action": "save", "node": child, "access": []string{l.group}}, false)
	l.action(id, 1, "toggle", false)
	st, body := fcRequest(t, l.f, "GET", "server/UniProxy/user"+fcNodeQuery, "", "")
	if st != 200 || bytes.Count(body, []byte(`"id":123`)) != 1 {
		t.Fatal("missing parent roster", st)
	}
	var groups []struct {
		ID  string  `json:"id"`
		Old []int64 `json:"old_rates"`
	}
	must(t, l.f.admin.Do(t.Context(), "GET", "/v1/admin/migration/groups", nil, &groups))
	found := false
	for _, g := range groups {
		if g.ID == l.group {
			found = len(g.Old) == 1 && g.Old[0] == 20000
		}
	}
	if !found {
		t.Fatal("group preview did not use parent rate", groups)
	}
	for i := 0; i < 2; i++ {
		if st = fcPushWith(l.f, "LABPARENT123456789012", `{"123":[8,2]}`); st != 200 {
			t.Fatal("parent usage", st)
		}
	}
	countFC(t, l.f, "SELECT count(*) FROM accounts WHERE used=7131", 1)
	countFC(t, l.f, "SELECT count(*) FROM fcboard_usage WHERE legacy_id=71 AND billed_up=16 AND billed_down=4", 1)
	parent.Rate = 25000
	l.write(map[string]any{"action": "save", "node": parent, "revision": 2}, false)
	if st = fcPushWith(l.f, "LABPARENT123456789012", `{"123":[8,2]}`); st != 200 {
		t.Fatal("replay after changing multiplier", st)
	}
	countFC(t, l.f, "SELECT count(*) FROM accounts WHERE used=7131", 1)
	l.action(id, 2, "toggle", false)
	st, body = fcRequest(t, l.f, "GET", "server/UniProxy/user"+fcNodeQuery, "", "")
	if st != 200 || bytes.Contains(body, []byte(`"id":123`)) {
		t.Fatal("grant not revoked", st)
	}
}

func TestFCBoardLegacyNodesNamespaces(t *testing.T) {
	l, _ := newNodeLab(t)
	n := legacyDraft("VMess", "vmess", "vmess")
	n.Options.Network = "ws"
	n.Options.Host = "web.invalid"
	n.Options.Path = "/path"
	n.Options.TLS = 1
	req := map[string]any{"action": "save", "node": n, "number": 71, "token": "node-credential-A", "access": []string{l.group}}
	id := l.write(req, false)
	if id == 71 {
		t.Fatal("wire id collision")
	}
	n.ID = id
	n.Name = "Updated"
	req["node"] = n
	req["revision"] = 1
	req["token"] = "node-credential-B"
	l.write(req, false)
	l.write(req, true)
	l.action(id, 2, "toggle", false)
	check := func(kind, key string, want int) {
		t.Helper()
		st, data := fcRequest(t, l.f, "GET", "server/UniProxy/config?node_id=71&node_type="+kind+"&token="+key, "", "")
		if st != want || st == 200 && (!bytes.Contains(data, []byte("networkSettings")) || !bytes.Contains(data, []byte("web.invalid"))) {
			t.Fatal(kind, st)
		}
	}
	check("vmess", "node-credential-A", 401)
	check("v2node", "node-credential-B", 401)
	check("vmess", "node-credential-B", 200)
	check("v2ray", "node-credential-B", 200)
	order := []map[string]int64{{"id": id, "revision": 3}, {"id": 72, "revision": 1}, {"id": 71, "revision": 1}}
	sorted := map[string]any{"action": "order", "order": order}
	l.write(sorted, false)
	l.write(sorted, true)
	var data struct {
		Nodes []struct {
			Node control.FCBoardNode `json:"node"`
		} `json:"nodes"`
	}
	must(t, json.Unmarshal(l.list(), &data))
	if data.Nodes[0].Node.ID != id || data.Nodes[0].Node.Rank != 1 {
		t.Fatal("ordering")
	}
	countFC(t, l.f, "SELECT count(*) FROM fcboard_nodes WHERE enabled AND legacy_id=71", 1)
}

func TestFCBoardLegacyNodesEncryptedProtocols(t *testing.T) {
	dart := os.Getenv("FCBOARD_DART")
	if dart == "" {
		t.Skip("requires the old Dart subscription decoder")
	}
	l, _ := newNodeLab(t)
	key := secureRandom(32)
	dir := t.TempDir()
	dep, e := filepath.Abs("../../../FC-Board")
	must(t, e)
	// Match the minimum read-only runtime documented for operators.
	for _, rel := range []string{"app/Protocols/FastCatV1.php", "app/Protocols/ClashMeta.php",
		"app/Services/FastCatSubscriptionCipher.php", "app/Services/FastCatAutoGrants.php",
		"app/Services/NodeEntryPoolService.php", "app/Services/NodeSecurity/UaClassifierService.php",
		"app/Utils/Helper.php", "resources/rules/default.clash.yaml", "vendor/symfony/yaml", "vendor/symfony/deprecation-contracts"} {
		dst := filepath.Join(dir, "FC-Board", rel)
		must(t, os.MkdirAll(filepath.Dir(dst), 0700))
		must(t, os.Symlink(filepath.Join(dep, rel), dst))
	}
	runtime, e := json.Marshal(map[string]any{"accept_old_links": true, "key_id": "lab", "key": key, "nodes": map[string]any{}})
	must(t, e)
	must(t, os.WriteFile(filepath.Join(dir, "runtime.json"), runtime, 0600))
	must(t, l.f.svc.FCBoard.LoadLegacyRuntime(dir))
	b := l.f.svc.FCBoard
	b.RequireSettings = true
	b.GatewayKey = secureRandom(32)
	c := map[string]any{"revision": 0, "enabled": true, "until": b.Until, "gateway_urls": []string{"https://a.invalid"}, "domains": []string{"https://api.invalid"}, "member_url": "https://site.invalid/member"}
	const settings = "/v1/admin/legacy-config"
	if l.f.admin.Do(t.Context(), "POST", settings, c, nil) == nil {
		t.Fatal("accepted unconfigured nodes")
	}
	l.action(71, 1, "toggle", false)
	protocols := []string{"fcn-v1", "fcn-v2", "fcn-v3", "fcn-v4", "vmess", "vless", "trojan", "shadowsocks", "hysteria", "hysteria2", "tuic", "anytls"}
	for i, proto := range protocols {
		kind := "v2node"
		if proto == "hysteria" {
			kind = proto
		}
		n := legacyDraft("Test-"+proto, kind, proto)
		if proto == "shadowsocks" {
			n.Options.Cipher = "2022-blake3-aes-128-gcm"
		}
		if proto == "vmess" || proto == "vless" {
			n.Options.TLS = 1
			n.Options.Network = "ws"
			n.Options.Path = "/sample"
		}
		p := map[string]any{"tls_settings": map[string]string{"key_file": "never-share-this"}}
		if proto == "hysteria2" {
			p["obfs_password"] = "client-transport-value"
			n.Options.Obfs = "salamander"
		}
		id := l.write(map[string]any{"action": "save", "node": n, "private": p, "access": []string{l.group}, "token": fmt.Sprintf("node-credential-%02d", i)}, false)
		l.action(id, 1, "toggle", false)
	}
	const ua = "FastCat/3.9.0 platform/iOS"
	path := "client/subscribe?token=" + strings.Repeat("sub", 12) + "&flag=fastcat-v1"
	if st, _ := fcRequest(t, l.f, "GET", path, "", ua); st != 503 {
		t.Fatal("served before activation", st)
	}
	must(t, l.f.admin.Do(t.Context(), "POST", settings, c, nil))
	st, body := fcRequest(t, l.f, "GET", path, "", ua)
	c["enabled"], c["revision"] = false, 1
	must(t, l.f.admin.Do(t.Context(), "POST", settings, c, nil))
	if status, _ := fcRequest(t, l.f, "GET", path, "", ua); status != 503 {
		t.Fatal("served disabled subscription", status)
	}
	if st != 200 || bytes.Contains(body, []byte("Test-")) {
		t.Fatal("subscription", st)
	}
	cmd := exec.CommandContext(t.Context(), dart, "--disable-dart-dev", "probe.dart")
	cmd.Dir = "../../tests/migration/dart"
	raw, e := json.Marshal(map[string]any{"key": key, "envelope": string(body), "protocols": true})
	must(t, e)
	cmd.Stdin = bytes.NewReader(raw)
	out, e := cmd.Output()
	must(t, e)
	var result map[string]string
	must(t, json.Unmarshal(out, &result))
	if len(result) != len(protocols) {
		t.Fatalf("received %v", result)
	}
	for _, proto := range protocols {
		want := proto
		if proto == "fcn-v1" || proto == "fcn-v2" {
			want = "fcn"
		}
		if proto == "shadowsocks" {
			want = "ss"
		}
		if result["Test-"+proto] != want {
			t.Fatal("wrong type", proto, result)
		}
	}
}
