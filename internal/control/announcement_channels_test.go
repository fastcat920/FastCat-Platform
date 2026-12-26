package control_test

import (
	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/client"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

// Stub all provider requests at their transport boundary. No live credentials.
func annMockTG(t *testing.T, f *fixture, c client.Client, now int64) *int {
	t.Helper()
	ctx := t.Context()
	var bot int64
	must(t, f.admin.Do(ctx, "POST", cloudDesk+"notify-channel-save", annMap{"enabled": true, "token": "123456:test-only-never-send-bot-credential", "name": "member", "chat_id": "-20001"}, &bot))
	var command string
	sent := 0
	f.svc.TelegramTransport = noticeHTTP(func(r *http.Request) (*http.Response, error) {
		var out string
		switch {
		case strings.HasSuffix(r.URL.Path, "/getWebhookInfo"):
			out = `{"url":""}`
		case strings.HasSuffix(r.URL.Path, "/getMe"):
			out = `{"id":123456,"username":"fastcat_test_bot","is_bot":true}`
		case strings.HasSuffix(r.URL.Path, "/getUpdates"):
			out = command
		case strings.HasSuffix(r.URL.Path, "/sendMessage"):
			raw, err := io.ReadAll(r.Body)
			must(t, err)
			if strings.Contains(string(raw), mail) || strings.Contains(string(raw), "详情内容") {
				t.Fatal("private data sent to TG")
			}
			sent++
			out = "true"
		default:
			t.Fatal("unsupported Telegram request")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true,"result":` + out + "}"))}, nil
	})
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/notifications/bot", annMap{"confirmed": true, "id": bot}, nil))
	var v struct{ URL string }
	must(t, c.Do(ctx, "POST", "/v1/account/telegram/link", annMap{"confirmed": true}, &v))
	u, err := url.Parse(v.URL)
	must(t, err)
	command = fmt.Sprintf(`[{"update_id":2,"message":{"date":%d,"from":{"id":123},"chat":{"id":123,"type":"private"},"text":%q}}]`, now, "/start "+u.Query().Get("start"))
	must(t, f.svc.PollTelegram(ctx, now+5))
	noticeCount(t, f, "SELECT count(*) FROM notification_bindings WHERE chat='123'", 1)
	sent = 0
	return &sent
}
func TestAnnouncementChannelDelivery(t *testing.T) {
	mockCloud(t)
	f := newFixture(t, time.Hour)
	ctx := t.Context()
	mailer := &noticeMailer{}
	f.svc.Mailer = mailer
	android := annDevice(t, f, "android")
	ios := annDevice(t, f, "ios")
	now := time.Now().Unix()
	mock := testPushConfig(t, f)
	must(t, f.admin.Do(ctx, "POST", pushBase+"user_fcm/save", pushInput(0, testFirebase(t)), nil))
	must(t, f.admin.Do(ctx, "POST", pushBase+"user_apns/save", pushInput(0, appleKey(t)), nil))
	must(t, android.Do(ctx, "POST", annInbox+"/push/register", api.PushRegistration{DeviceID: "account-installation-001", Platform: "android", Provider: "fcm", Enabled: true, Token: strings.Repeat("a", 64)}, nil))
	must(t, ios.Do(ctx, "POST", annInbox+"/push/register", api.PushRegistration{DeviceID: "account-installation-002", Platform: "ios", Provider: "apns", Environment: "sandbox", Enabled: true, Token: strings.Repeat("b", 64)}, nil))
	tg := annMockTG(t, f, android, now)
	now += 10
	saveAnn(t, f, initialAnn("important"), "publish")
	issue(t, f, now)
	issue(t, f, now+30)
	expect(t, len(mock.payloads) == 1 && *tg == 0, "smart push %d TG %d", len(mock.payloads), *tg)
	noticeDrain(t, f, now+601)
	expect(t, *tg == 1, "unread Telegram count %d", *tg)
	b := initialAnn("critical")
	b["policy"].(annMap)["level"] = "urgent"
	saveAnn(t, f, b, "publish")
	issue(t, f, now+610)
	expect(t, len(mock.payloads) == 3 && *tg == 2, "urgent push %d TG %d", len(mock.payloads), *tg)
	query := `SELECT count(*) FROM notification_deliveries j JOIN notification_messages m ON j.message_id=m.id WHERE m.resource='critical' AND m.recipient=(SELECT id FROM accounts WHERE email=$1) AND j.channel='mail' AND j.state='accepted'`
	noticeCount(t, f, query, 0, mail)
	noticeDrain(t, f, now+1511)
	noticeCount(t, f, query, 1, mail)
	noticeDrain(t, f, now+3400)
	expect(t, *tg == 2 && len(mock.payloads) == 3, "duplicate sends")
}
