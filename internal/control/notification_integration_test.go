package control_test

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"fastcat.local/platform/api"
)

// Exercise the actual checkout, signed payment callback, rule API and client
// receipt together. Only calls to the external providers are substituted.
func TestNoticePaymentFanoutAndReplay(t *testing.T) {
	mockCloud(t)
	x := sale(t)
	ctx, f := t.Context(), x.fixture
	type M = map[string]any
	const inbox = "/v1/account/notifications"
	const admin = "/v1/admin/notifications"
	var bot int64
	must(t, f.admin.Do(ctx, "POST", cloudDesk+"notify-channel-save", M{"name": "本地测试", "enabled": true, "token": "123456:test-only-never-send-bot-credential", "chat_id": "-10019"}, &bot))
	noticeExec(t, f, "UPDATE notification_service_bot SET bot=$1,identity_id=123456", bot)
	noticeExec(t, f, "INSERT INTO notification_bindings SELECT id,$1,'30204',9,123456 FROM accounts WHERE email=$2", bot, mail)
	m := &noticeMailer{}
	f.svc.Mailer = m
	calls := 0
	f.svc.TelegramTransport = noticeHTTP(func(r *http.Request) (*http.Response, error) {
		calls++
		b, err := io.ReadAll(r.Body)
		must(t, err)
		expect(t, strings.Contains(string(b), "30204") && !strings.Contains(string(b), "-10019"), "payment went to shared group")
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true}`))}, nil
	})
	push := testPushConfig(t, f)
	must(t, f.admin.Do(ctx, "POST", pushBase+"user_apns/save", pushInput(0, appleKey(t)), nil))
	must(t, x.user.Do(ctx, "POST", inbox+"/push/register", api.PushRegistration{
		DeviceID: "client-payment-test", Platform: "ios", Provider: "apns", Environment: "sandbox", Enabled: true, Token: strings.Repeat("ab", 32),
	}, nil))
	for revision, scenario := range []struct {
		mode                  string
		accepted, skippedRead int
	}{
		{mode: "parallel", accepted: 4},
		{mode: "unread", accepted: 1, skippedRead: 3},
	} {
		mode := scenario.mode
		rule := M{"enabled": true, "channels": []string{"inbox", "mail", "telegram", "push"}, "mode": mode}
		if mode == "unread" {
			rule["delay"] = 60
		}
		must(t, f.admin.Do(ctx, "POST", admin+"/rule", M{"kind": "order.paid", "rule": rule, "revision": revision}, nil))
		_, req := x.prepare("silver", 1, "payment-notice-"+mode)
		o := x.place(req)
		now := time.Now().Unix()
		p := api.Payment{Reference: "pay-" + o.Number, Order: o.ID, Amount: o.Quote.Payable, Currency: "CNY", Timestamp: now}
		callback := func() {
			t.Helper()
			expect(t, f.payment(t, p, x.key) == http.StatusOK, "callback failed")
		}
		callback()
		callback()
		noticeDrain(t, f, now+2)
		var feed struct {
			Items []struct {
				ID                                int64
				Kind, Destination, Resource, Body string
			}
		}
		must(t, x.user.Do(ctx, "GET", inbox, nil, &feed))
		var id int64
		for _, item := range feed.Items {
			if item.Kind == "order.paid" && item.Resource == o.ID {
				expect(t, id == 0 && item.Destination == "orders" && strings.Contains(item.Body, o.Number), "duplicate or wrong payment message")
				id = item.ID
			}
		}
		expect(t, id != 0, "missing payment notice")
		must(t, x.user.Do(ctx, "POST", inbox+"/receipt", M{"ids": []int64{id}, "read": true}, nil))
		callback()
		noticeDrain(t, f, now+600)
		expect(t, m.sent.Load() == 1 && calls == 1 && len(push.payloads) == 1, "duplicate or missing %s dispatch mail=%d telegram=%d push=%d", mode, m.sent.Load(), calls, len(push.payloads))
		expect(t, !strings.Contains(push.payloads[0], o.Number) && !strings.Contains(push.payloads[0], mail), "lock screen leaked private text")
		noticeCount(t, f, "SELECT count(*) FROM notification_events WHERE kind='order.paid' AND ref=$1", 1, o.ID)
		noticeCount(t, f, "SELECT count(*) FROM notification_deliveries WHERE message_id=$1", 4, id)
		noticeCount(t, f, "SELECT count(*) FROM notification_deliveries WHERE message_id=$1 AND state='accepted'", scenario.accepted, id)
		noticeCount(t, f, "SELECT count(*) FROM notification_deliveries WHERE message_id=$1 AND code='READ'", scenario.skippedRead, id)
	}
}
