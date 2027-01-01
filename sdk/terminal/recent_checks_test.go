package terminal

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"fastcat.local/platform/sdk/client"
)

func TestDiagnosticHistoryScope(t *testing.T) {
	m := Engine{}
	body := json.RawMessage(`{"page":"lineCheck","domain":"example.org","full":true,"actual":"a","connected":true}`)
	view := map[string]any{"checkedAt": int64(1)}
	m.rememberCheck("lineCheck", body, view)
	read := func(raw string) bool {
		t.Helper()
		got, err := m.readCheck(json.RawMessage(raw))
		if err != nil {
			t.Fatal(err)
		}
		return got.(map[string]any)["checkedAt"] != nil
	}
	if !read(string(body)) {
		t.Fatal("valid history missing")
	}
	for _, change := range []string{`"example.org"`, `"a"`, `"connected"`} {
		m.rememberCheck("lineCheck", body, view)
		if read(strings.Replace(string(body), change, `"different"`, 1)) {
			t.Fatal("unrelated report visible", change)
		}
	}
	m.rememberCheck("lineCheck", body, view)
	old := m.reports["lineCheck"]
	old.at = time.Now().Add(-10 * time.Minute)
	m.reports["lineCheck"] = old
	if read(string(body)) {
		t.Fatal("expired history visible")
	}
	m.rememberCheck("lineCheck", body, view)
	m.clear()
	if read(string(body)) {
		t.Fatal("cross-account history")
	}
}
func TestMediaChoiceFullRetainsCustom(t *testing.T) {
	m := Engine{mediaNames: []string{"Netflix", "ChatGPT", "Claude"}}
	for _, input := range []string{`{"custom":true}`, `{"custom":true,"services":["not a target"]}`, `{"custom":true,"services":["Netflix","Netflix"]}`} {
		if _, err := m.changeMediaMode([]byte(input)); err == nil {
			t.Fatal("invalid choice accepted", input)
		}
	}
	if _, err := m.changeMediaMode([]byte(`{"custom":true,"services":["Claude"]}`)); err != nil {
		t.Fatal(err)
	}
	out, err := m.changeMediaMode([]byte(`{"custom":false}`))
	if err != nil || out.(map[string]any)["custom"] != false || len(m.sess.Tools.Media) != 1 || m.sess.Tools.Media[0] != "Claude" {
		t.Fatalf("selection lost: %v %v", out, err)
	}
}
func TestDiagnosticGroupsAndPartialProgress(t *testing.T) {
	samples := []client.Result{{Stage: "dns"}, {Stage: "download"}, {Stage: "interface"}, {Stage: "conclusion"}, {Stage: "transport"}, {Stage: "http-xiaomi"}, {Stage: "https-huawei"}, {Stage: "vpn-google"}}
	m := Engine{}
	m.partialReport("lineCheck", "dns", len(samples), samples)
	r := map[string]any{"items": samples}
	finishReport("lineCheck", r)
	items := r["items"].([]client.Result)
	for i, group := range []string{"诊断结论", "下载测速", "网络类型", "DNS 与 IP 连通性", "节点分层检测", "本机 HTTP", "本机 HTTPS", "节点代理 HTTPS"} {
		if m.progress.Load().Items[i].Section != group || items[i].Section != group {
			t.Fatalf("wrong order: %+v", items)
		}
	}
	if samples[0].Stage != "dns" || samples[0].Section != "" {
		t.Fatal("mutation of live samples")
	}
}
func TestDownloadLimitsAndCancellation(t *testing.T) {
	start := time.Now().Add(-1 * time.Second)
	data := strings.Repeat("a", 10000)
	row := measureDownload(context.Background(), start, strings.NewReader(data), client.Result{})
	if row.Status != "ok" || !speedMetric.MatchString(row.Value) || !strings.Contains(row.Detail, "0.01 MB") {
		t.Fatal(row)
	}
	stop, cancel := context.WithCancel(context.Background())
	cancel()
	if measureDownload(stop, start, strings.NewReader(data), client.Result{}).Status == "ok" {
		t.Fatal("cancelled download succeeded")
	}
	if measureDownload(context.Background(), start, strings.NewReader(""), client.Result{}).Status == "ok" {
		t.Fatal("empty download succeeded")
	}
}
