package control_test

import (
	"encoding/json"
	"io"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"fastcat.local/platform/internal/clouddesk"
)

func TestTelegramNotifications(t *testing.T) {
	failure := mockCloud(t)
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	staff, _ := f.staffAccount(t, "nonsuper", "support")
	type data = map[string]any
	const token = "123456:temporary-test-key-for-isolated-testing"
	expect(t, !clouddesk.Allowed("notify.webhook"), "admin can simulate public callback")
	expect(t, staff.Do(ctx, "POST", cloudDesk+"notify-center", data{}, nil) != nil, "support accessed bot")
	call := func(action string, in data, out any) {
		t.Helper()
		must(t, f.admin.Do(ctx, "POST", cloudDesk+"notify-"+action, in, out))
	}
	var ch, src int
	call("channel-save", data{"name": "提醒", "enabled": true, "thread_id": 7, "token": token, "chat_id": "-10099"}, &ch)
	call("channel-save", data{"name": "测试群", "id": ch, "enabled": true, "chat_id": "-10099"}, &ch)
	var bot struct{ Username string }
	call("verify", data{"id": ch}, &bot)
	expect(t, bot.Username == "fastcat_test_bot", "bot")
	call("source-save", data{"name": "华北", "channel_id": ch, "enabled": true}, &src)
	input := data{"id": src, "confirmed": true}
	expect(t, f.admin.Do(ctx, "POST", cloudDesk+"notify-channel-delete", data{"id": ch, "confirmed": true}, nil) != nil, "deleted referenced channel")
	var path string
	call("source-access", input, &path)
	expect(t, strings.HasPrefix(path, "/v1/hooks/aliyun/"), "hook path missing")
	post := func(remote, typ, body string, status int) string {
		t.Helper()
		r, err := f.server.Client().Post(f.server.URL+remote, typ, strings.NewReader(body))
		must(t, err)
		defer r.Body.Close()
		b, err := io.ReadAll(r.Body)
		must(t, err)
		expect(t, r.StatusCode == status, "hook status %d expected %d", r.StatusCode, status)
		return string(b)
	}
	const js = "application/json"
	event := `{"id":"a1","status":"OCCURRED","alertType":"addr_alert","domainAlertContent":{"domainName":"example.invalid","addressIp":"192.0.2.1"}}`
	post(path+"1", js, event, 404)
	post(strings.Replace(path, "/1?", "/2?", 1), js, event, 404)
	post(path, js, "{", 422)
	post(path, js, "[]", 422)
	post(path, js, strings.Repeat("0", 131073), 413)
	post(path, "text/plain", "error", 415)
	expect(t, strings.Contains(post(path, js, event, 200), `"duplicate":false`), "first event")
	expect(t, strings.Contains(post(path, js, event, 200), `"duplicate":true`), "dedupe")
	expect(t, strings.Contains(post(path, js, strings.Replace(event, "OCCURRED", "RESOLVED", 1), 200), `"duplicate":false`), "recovery deduped")
	post(path, "application/x-www-form-urlencoded", "text="+url.QueryEscape("check "+path), 200)
	list := func() []data {
		t.Helper()
		var b json.RawMessage
		call("center", data{}, &b)
		expect(t, !strings.Contains(string(b), token) && !strings.Contains(string(b), "secret") && !strings.Contains(string(b), "webhook_key") && !strings.Contains(string(b), "example.invalid"), "center included secrets or message payloads")
		var summary struct{ Deliveries []data }
		must(t, json.Unmarshal(b, &summary))
		return summary.Deliveries
	}
	deliveries := list()
	expect(t, len(deliveries) == 3, "deliveries %d", len(deliveries))
	var detail struct{ Message string }
	call("detail", data{"id": deliveries[0]["id"]}, &detail)
	expect(t, strings.Contains(detail.Message, "已隐藏") && !strings.Contains(detail.Message, path), "callback credential leaked")
	call("detail", data{"id": deliveries[2]["id"]}, &detail)
	expect(t, strings.Contains(detail.Message, "GTM") && strings.Contains(detail.Message, "example.invalid"), "GTM formatting")
	var certOnly struct{ Deliveries []data }
	call("list", data{}, &certOnly)
	expect(t, len(certOnly.Deliveries) == 0, "certificate listing exposed unrelated deliveries")
	call("process", data{}, nil)
	for _, v := range list() {
		expect(t, v["status"] == "sent", "not sent")
	}
	call("source-rotate", input, nil)
	post(path, js, event, 404)
	call("source-access", input, &path)
	call("source-save", data{"id": src, "name": "华北", "channel_id": ch, "enabled": true, "format": "original"}, nil)
	raw := `{ "id": "long", "status": "CHANGE", "data": "` + strings.Repeat("测", 5000) + `" }`
	post(path, js, raw, 200)
	first := list()[0]
	call("detail", data{"id": first["id"]}, &detail)
	expect(t, raw == detail.Message && first["part_count"] == float64(2), "raw or parts changed")
	must(t, os.WriteFile(failure, []byte("fail"), 0600))
	call("process", data{}, nil)
	first = list()[0]
	expect(t, first["status"] == "retry" && first["next_at"].(float64) >= float64(time.Now().Unix()+80), "retry after")
	must(t, os.Remove(failure))
	call("retry", data{"id": first["id"]}, nil)
	call("process", data{}, nil)
	expect(t, list()[0]["status"] == "sent", "manual retry failed")
	call("source-save", data{"id": src, "name": "关闭", "channel_id": ch, "enabled": false}, nil)
	post(path, js, event, 404)
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/settings", data{"revision": 1, "urls": data{"api": "https://mobile.example.org"}}, nil))
	var split string
	call("source-access", input, &split)
	expect(t, split == "https://mobile.example.org"+path, "split API callback origin")
	call("source-delete", input, nil)
	call("channel-delete", data{"id": ch, "confirmed": true}, nil)
}
