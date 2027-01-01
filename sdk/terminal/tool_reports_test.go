package terminal

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/client"
	"strings"
	"testing"
	"time"
)

func TestToolIsolation(t *testing.T) {
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	cfg := config{Base: "https://example.org", Name: "test"}
	open := func(stored string) *Engine {
		b, _ := json.Marshal(cfg)
		m, e := New(string(b), liveIdentity{k}, stored)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(m.Close)
		return m
	}
	m := open("")
	m.sess.Session = api.Session{Device: "first", Token: "secret", Expires: time.Now().Unix() + 100}
	m.c.Token = "secret"
	m.Invoke("toolChange", "{\"action\":\"auto\",\"auto\":true}")
	m.clear()
	cfg.Preferences = m.SavedTools()
	if strings.Contains(cfg.Preferences, "secret") || m.SavedSession() != "" {
		t.Fatal("credentials retained")
	}
	n := open("")
	n.sess.Session.Device = "second"
	if n.profiles[n.sess.toolKey()].Auto {
		t.Fatal("leak")
	}
	n.sess.Session.Device = "first"
	if !n.profiles[n.sess.toolKey()].Auto {
		t.Fatal("lost preferences")
	}
	n.sess.Base = "other"
	if n.profiles[n.sess.toolKey()].Auto {
		t.Fatal("realm leak")
	}
}
func TestReportPrivacy(t *testing.T) {
	r := map[string]any{"items": []client.Result{{Service: "private.example", Line: "private", Stage: "quic", Status: "ok"}, {Status: "warning"}, {Status: "timeout"}, {Status: "skipped"}}}
	finishReport("lineCheck", r)
	for _, k := range []string{"passed", "failed", "warning", "skipped"} {
		if r[k] != 1 {
			t.Fatal(k)
		}
	}
	if strings.Contains(r["report"].(string), "private") {
		t.Fatal("unsafe report")
	}
}

func TestDiagnosticPaths(t *testing.T) {
	for _, check := range []struct {
		active, local bool
		actual, want  string
	}{
		{false, false, "", "临时连接"},
		{false, true, "", "本机与临时连接"},
		{false, false, "private", "临时连接（当前节点）"},
		{false, true, "private", "本机与临时连接（当前节点）"},
		{true, false, "private", "当前隧道"},
		{true, true, "", "本机与当前隧道"},
	} {
		e := &Engine{}
		if check.active {
			e.active = &client.Connection{}
		}
		if got := e.diagnosticPath(check.actual, check.local); got != check.want {
			t.Fatal(got)
		}
		r := map[string]any{"probePath": check.want}
		before := time.Now().Unix()
		finishReport("lineCheck", r)
		if r["checkedAt"].(int64) < before || !strings.Contains(r["report"].(string), check.want) {
			t.Fatal(r)
		}
	}
	r := map[string]any{"probePath": "private"}
	finishReport("lineCheck", r)
	if strings.Contains(r["report"].(string), "private") {
		t.Fatal("unexpected route name in report")
	}
}

func TestSubscriptionOutcomes(t *testing.T) {
	a := api.Account{Plan: "active", Expires: 10, Quota: 5}
	if subscription(a, 9).Status != "ok" || subscription(a, 10).Detail != "套餐已过期" {
		t.Fatal("expiry")
	}
	a.Used = 5
	if subscription(a, 9).Detail != "流量已用完" {
		t.Fatal("quota")
	}
	a.Plan = "未开通"
	if subscription(a, 11).Detail != "未开通套餐" {
		t.Fatal("no plan")
	}
}

func TestCheckDomain(t *testing.T) {
	for _, s := range []string{"127.0.0.1", "http://example.org", "localhost", "bad/path", "::1", "10.0.0.0/8"} {
		if checkDomain(s) != "" {
			t.Fatal(s)
		}
	}
	if checkDomain("Example.Org") != "example.org" {
		t.Fatal("domain")
	}
}

func TestMediaCatalog(t *testing.T) {
	if len(builtins) != 16 || len(mediaCatalog(builtins)) != 16 {
		t.Fatal(builtins)
	}
	for _, tc := range []struct {
		name               string
		code               int
		body, want, region string
	}{
		{"Netflix", 404, "", "originalsOnly", ""}, {"Claude", 403, "just a moment", "verification", ""},
		{"ChatGPT", 200, "unsupported_country", "restricted", ""}, {"TikTok", 200, "\"region\":\"jp\"", "ok", "JP"},
		{"YouTube Premium", 200, "", "uncertain", ""}, {"Prime Video", 200, "\"currentTerritory\":\"US\"", "ok", "US"},
		{"Disney+", 302, "", "uncertain", ""}, {"Max", 200, "countryCode=SG", "ok", "SG"},
	} {
		r := client.Result{Service: tc.name, HTTP: tc.code}
		mediaResult(&r, tc.body, "")
		if r.Status != tc.want || r.Region != tc.region {
			t.Fatal(r)
		}
	}
}

func TestExitRegionPrivacy(t *testing.T) {
	if traceRegion("ip=192.0.2.1\nloc=SG\n") != "SG" || traceRegion("loc=SG secret\n") != "" {
		t.Fatal("region")
	}
	report := map[string]any{"items": []client.Result{{Region: "private"}}, "exitRegion": "private"}
	finishReport("mediaCheck", report)
	if strings.Contains(report["report"].(string), "private") {
		t.Fatal("region leaked data")
	}
}

func TestDiagnosticPartialSnapshot(t *testing.T) {
	m := &Engine{}
	rows := []client.Result{{Stage: "dns", Status: "ok"}}
	m.partial("dns", 2, rows)
	rows[0].Status = "timeout"
	v := m.progress.Load()
	if v.Items[0].Status != "ok" || v.Done != 1 || v.Total != 2 {
		t.Fatal(v)
	}
	samples := dialSamples{rows: make(map[string]client.Result)}
	samples.observe("transport", time.Millisecond, nil)
	samples.observe("transport", 2*time.Second, invalid)
	result := samples.results(true)
	if result[0].Status != "skipped" || result[1].Millis != 1 || result[2].Status != "skipped" {
		t.Fatal(result)
	}
}

func TestDiagnosticRepair(t *testing.T) {
	rows := []client.Result{{Stage: "tunnel", Status: "skipped"}}
	if serviceRepair(rows) != "" {
		t.Fatal("skipped probe should not restart the VPN")
	}
	rows = append(rows, client.Result{Stage: "vpn", Status: "warning"})
	if serviceRepair(rows) != "connect" {
		t.Fatal("missing connection repair")
	}
	rows = append(rows, client.Result{Stage: "gateway", Status: "timeout"})
	if serviceRepair(rows) != "refresh" {
		t.Fatal("gateway outage must not disrupt VPN")
	}
}

func TestDiagnosticRegionalSignals(t *testing.T) {
	for _, v := range [][3]string{{"ChatGPT", "loc=JP", "JP"}, {"Claude", "ip=127.0.0.1", ""}, {"Grok", "loc=CA", "CA"}, {"BBC iPlayer", "\"X-Country\":\"gb\"", "GB"}, {"DAZN", "\"GeolocatedCountry\":\"es\"", "ES"}} {
		target := webTarget{v[0], "region", regionalTargets(v[0])[0], 200}
		if regionalSignal(target, v[1]) != v[2] {
			t.Fatal(v[0])
		}
	}
	r := client.Result{Line: "a"}
	if applyRegion(&r, client.Result{Line: "b", Status: "ok", Region: "US"}) || r.Region != "" || len(regionalTargets("custom")) != 0 {
		t.Fatal("cross-line or custom probe")
	}
}

func TestDiagnosticRuleFeedback(t *testing.T) {
	m := &Engine{}
	m.sess.Tools.Rules = []toolRule{{Host: "example.org"}}
	v, e := m.checkRule(json.RawMessage("{\"action\":\"add\",\"host\":\"+.EXAMPLE.org.\"}"))
	if e != nil || v.(map[string]any)["index"] != 1 || ruleDestination("+.127.0.0.1") != "" {
		t.Fatal(v, e)
	}
	m.sess.Tools.Mode = "global"
	if !strings.Contains(m.rulesHint(), "全局") {
		t.Fatal(m.rulesHint())
	}
	m.rememberNetwork(api.Network{Version: "test", Lines: []api.Line{}, Routing: &api.ClientRouting{DisableCustom: true}}, true)
	if !strings.Contains(m.rulesHint(), "停用") {
		t.Fatal(m.rulesHint())
	}
	for _, s := range []string{"{\"fallback\":\"1.1.1.1\"}", "{\"dns\":\"1.1.1.1,2606:4700:4700::1111\",\"noIPv6\":true}"} {
		v, e := checkResolvers(json.RawMessage(s))
		if e != nil || v.(map[string]any)["reason"] == nil {
			t.Fatal(v, e)
		}
	}
}

func TestDiagnosticLogRestore(t *testing.T) {
	m := &Engine{}
	m.sess.Session.Device = "A"
	m.c.Token = "private"
	for i := 0; i < 110; i++ {
		m.noteTool("connect", nil, nil)
		m.noteTool("disconnect", nil, nil)
	}
	prefs := m.SavedTools()
	if strings.Contains(prefs, "private") {
		t.Fatal("sensitive log")
	}
	n := &Engine{}
	n.c.Token = "other"
	n.sess.Session.Device = "B"
	n.restoreLogs(prefs)
	if len(n.toolEvents) > 0 {
		t.Fatal("account leak")
	}
	n.sess.Session.Device = "A"
	n.restoreLogs(prefs)
	if len(n.toolEvents) != 100 {
		t.Fatal(len(n.toolEvents))
	}
	m.Invoke("toolLogClear", "")
	if strings.Contains(m.SavedTools(), "recent") {
		t.Fatal("not cleared")
	}
}
