package control_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/control"
)

func fcNode(id, g int64) control.FCBoardNode {
	return control.FCBoardNode{ID: id, Name: "Example", Groups: []int64{g}, Protocol: "fcn-v4", Enabled: true, Rate: 12500,
		Visibility: "allowlist", Mode: "primary_only", SNI: "vpn.invalid",
		CheckURL: "https://probe.invalid/test", Interval: 120,
		Entries: []control.FCBoardEndpoint{{Host: "a.invalid", Port: 443, Name: "A", Primary: true}, {Host: "b.invalid", Port: 5001, Name: "B"}},
		Policies: []control.FCBoardPolicy{{Family: "FastCat", Platform: "iOS", Min: "3.8.0", Visibility: "show", Mode: "auto_fallback"},
			{Family: "FastCat", Platform: "Android", Min: "3.9.0", Visibility: "show", Mode: "primary_only"}}}
}
func fcLoginSnapshot(t *testing.T) (control.FCBoardSnapshot, string) {
	x := fcMoney(t)
	old := strings.Repeat("business", 6)
	x.Sessions = []control.FCBoardSession{{User: 123, Digest: api.Hash([]byte(old)), Expires: time.Now().Add(time.Hour).Unix()}}
	x.Users[0].SubscriptionHash = api.Hash([]byte(strings.Repeat("sub", 12)))
	x.Nodes = []control.FCBoardNode{fcNode(71, 8), fcNode(72, 7)}
	x.Nodes[1].Name = "Forbidden"
	return x, old
}
func fcRequest(t *testing.T, f *fixture, method, route, auth, agent string) (int, []byte) {
	t.Helper()
	req, e := http.NewRequestWithContext(t.Context(), method, f.server.URL+"/api/v1/"+route, nil)
	must(t, e)
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	if agent != "" {
		req.Header.Set("User-Agent", agent)
	}
	resp, e := f.server.Client().Do(req)
	must(t, e)
	defer resp.Body.Close()
	data, e := io.ReadAll(resp.Body)
	must(t, e)
	return resp.StatusCode, data
}
func TestFCBoardClientQueries(t *testing.T) {
	f := migrationFixture(t)
	f.svc.FCBoard.PublicOrigin = "https://app.invalid"
	x, credential := fcLoginSnapshot(t)
	_, e := f.svc.ImportFCBoard(t.Context(), &x, true)
	must(t, e)
	for _, entry := range []struct {
		path     string
		contains string
	}{
		{"user/info", `"transfer_enable":8000`}, {"user/getSubscribe?lang=en", `"name":"Quarter"`}, {"user/getSubscribe", `"d":4111`},
		{"user/order/fetch?paginate=1&pageSize=1", `"total":3`}, {"user/order/check?trade_no=" + fcExampleOrder, `"data":4`},
		{"user/order/detail?trade_no=" + fcExampleOrder, `"total_amount":1500`}, {"user/order/fetch?status=2", `"status":2`},
	} {
		status, b := fcRequest(t, f, "GET", entry.path, "Bearer "+credential, "FastCat/3.9.0")
		if status != 200 || !bytes.Contains(b, []byte(entry.contains)) || bytes.Contains(b, []byte("demo_tx")) || bytes.Contains(b, []byte(credential)) {
			t.Fatal("old client response", entry.path, status)
		}
	}
	for _, wrong := range []string{"", strings.Repeat("sub", 12), "Bearer Bearer " + credential} {
		st, _ := fcRequest(t, f, "GET", "user/info", wrong, "")
		if st != 401 {
			t.Fatal("unauthorized access", st)
		}
	}
	st, _ := fcRequest(t, f, "GET", "user/order/detail?trade_no=other", credential, "")
	if st != 404 {
		t.Fatal("cross-account receipt", st)
	}
	st, _ = fcRequest(t, f, "POST", "user/order/save", credential, "")
	if st != 409 {
		t.Fatal("legacy purchase", st)
	}
	_, e = f.db.Exec(t.Context(), "UPDATE fcboard_sessions SET revoked=true")
	must(t, e)
	st, _ = fcRequest(t, f, "GET", "user/getSubscribe", credential, "")
	if st != 401 {
		t.Fatal("revoked session", st)
	}
}
func TestFCBoardLegacySubscription(t *testing.T) {
	dart := os.Getenv("FCBOARD_DART")
	if dart == "" {
		t.Skip("run the isolated Dart decoder fixture")
	}
	php, e := exec.LookPath("php")
	must(t, e)
	script, e := filepath.Abs("../../tools/fcboard/render.php")
	must(t, e)
	key := secureRandom(32)
	f := migrationFixture(t)
	f.svc.FCBoard.Renderer = &control.FCBoardRenderer{PHP: php, Script: script, KeyID: "lab", Key: key, Slots: make(chan struct{}, 2)}
	f.svc.FCBoard.PublicOrigin = "https://app.invalid"
	x, credential := fcLoginSnapshot(t)
	_, e = f.svc.ImportFCBoard(t.Context(), &x, true)
	must(t, e)
	st, b := fcRequest(t, f, "GET", "user/getSubscribe", credential, "")
	if st != 200 {
		t.Fatal(st)
	}
	var doc struct {
		Data struct {
			URL string `json:"subscribe_url"`
		} `json:"data"`
	}
	must(t, json.Unmarshal(b, &doc))
	u, e := url.Parse(doc.Data.URL)
	must(t, e)
	if u.Host != "app.invalid" || u.Scheme != "https" || u.Path != "/api/v1/client/subscribe" {
		t.Fatal("untrusted origin")
	}
	path := "client/subscribe?" + u.RawQuery
	check := func(path, agent string, expected int, fallback bool) {
		status, b := fcRequest(t, f, "GET", path, "", agent)
		if expected == 0 {
			if status == 200 {
				t.Fatal("unauthorized or incompatible configuration")
			}
			return
		}
		if status != 200 || bytes.Contains(b, []byte("Example")) {
			t.Fatalf("subscription %s status %d", agent, status)
		}
		raw, e := json.Marshal(map[string]any{"envelope": string(b), "key": key, "uuid": x.Users[0].UUID})
		must(t, e)
		cmd := exec.CommandContext(t.Context(), dart, "--disable-dart-dev", "probe.dart")
		cmd.Dir = "../../tests/migration/dart"
		cmd.Stdin = bytes.NewReader(raw)
		out, e := cmd.Output()
		if e != nil {
			if ee, ok := e.(*exec.ExitError); ok {
				t.Log(string(ee.Stderr))
			}
			t.Fatal(e)
		}
		var result struct {
			Names    []string
			Fallback bool
		}
		must(t, json.Unmarshal(out, &result))
		if len(result.Names) != expected || result.Fallback != fallback || !strings.HasPrefix(result.Names[0], "Example") {
			t.Fatal(result)
		}
	}
	modern := "FastCat/3.9.0 platform/iOS"
	check(path, modern, 0, false)
	path += "&flag=fastcat-v1"
	check(path, modern, 2, true)
	check(path, "FastCat/3.9.0 platform/Android", 1, false)
	check(path, "FastCat/3.7.9 platform/iOS", 0, false)
	check(path, "FastCat/3.9.0 platform/Linux", 0, false)
	check("client/subscribe?token="+strings.Repeat("sub", 12)+"&flag=fastcat-v1", modern, 0, false)
	_, e = f.db.Exec(t.Context(), "UPDATE fcboard_sessions SET revoked=true")
	must(t, e)
	check(path, modern, 0, false)
}
func TestFCBoardEntryValidation(t *testing.T) {
	f := migrationFixture(t)
	for _, edit := range []func(*control.FCBoardNode){
		func(n *control.FCBoardNode) { n.Entries[0].Primary = false },
		func(n *control.FCBoardNode) { n.Protocol = "unsupported" },
		func(n *control.FCBoardNode) { n.Pin = "invalid" },
		func(n *control.FCBoardNode) { n.Groups = []int64{909} },
		func(n *control.FCBoardNode) { n.Visibility = "unknown" },
	} {
		x, _ := fcLoginSnapshot(t)
		edit(&x.Nodes[0])
		r, e := f.svc.ImportFCBoard(t.Context(), &x, true)
		if e == nil || len(r.Issues) == 0 {
			t.Fatal("unvalidated node")
		}
		countFC(t, f, "SELECT count(*) FROM fcboard_nodes", 0)
	}
}

func TestFCBoardPortalGuide(t *testing.T) {
	f := migrationFixture(t)
	x, token := fcLoginSnapshot(t)
	_, e := f.svc.ImportFCBoard(t.Context(), &x, true)
	must(t, e)
	f.svc.FCBoard.MemberURL = "https://portal.invalid/"
	for _, p := range []string{"plan/fetch", "order/save", "order/checkout"} {
		m := "GET"
		if p != "plan/fetch" {
			m = "POST"
		}
		status, b := fcRequest(t, f, m, "user/"+p+"?lang=en", token, "")
		if status != 409 || !bytes.Contains(b, []byte("https://portal.invalid/")) || !bytes.Contains(b, []byte("renew")) || bytes.Contains(b, []byte(token)) {
			t.Fatal("portal fallback", status)
		}
	}
	f.svc.FCBoard.MemberURL = "https://userinfo@wrong.invalid/?s=abc"
	_, b := fcRequest(t, f, "POST", "user/order/save", token, "")
	if bytes.Contains(b, []byte("wrong.invalid")) {
		t.Fatal("invalid link")
	}
	countFC(t, f, "SELECT count(*) FROM orders WHERE status='pending'", 0)
}
