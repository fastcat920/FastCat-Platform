package control_test

import (
	"fastcat.local/platform/api"
	"strings"
	"testing"
	"time"
)

func TestNoticeNativeEndpoint(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	c := f.device(t)
	_, err := c.Login(ctx, mail, pass, "mobile")
	must(t, err)
	mock := testPushConfig(t, f)
	root := "/v1/account/notifications"
	now := time.Now().Unix()
	type M = map[string]any
	var summary struct {
		Unread int
		Latest int64
		Alerts []int64
	}
	sync := func() {
		t.Helper()
		must(t, c.Do(ctx, "POST", root+"/sync", M{"local": true, "platform": "windows"}, &summary))
	}
	sync()
	noticeExec(t, f, `INSERT INTO notification_rules VALUES('system.test',1,'{"enabled":true,"channels":["inbox","push"],"mode":"parallel"}',0)`)
	event := func(id string) {
		t.Helper()
		noticeExec(t, f, "SELECT notify_enqueue('system.test',$1,id,'{}',$2) FROM accounts WHERE email=$3", id, now, mail)
		noticeDrain(t, f, now)
	}
	event("desktop")
	sync()
	expect(t, summary.Unread >= 1 && len(summary.Alerts) == 1 && summary.Alerts[0] == summary.Latest, "native retrieval failed")
	var single struct{ Items []struct{ ID int64 } }
	must(t, c.Do(ctx, "POST", root+"/list", M{"message": summary.Latest}, &single))
	expect(t, len(single.Items) == 1 && single.Items[0].ID == summary.Latest, "direct message lookup")
	sync()
	expect(t, len(summary.Alerts) == 0, "duplicate native delivery")
	noticeCount(t, f, "SELECT count(*) FROM notification_deliveries WHERE code='CLIENT_FETCHED'", 1)
	must(t, f.admin.Do(ctx, "POST", pushBase+"user_fcm/save", pushInput(0, testFirebase(t)), nil))
	must(t, f.admin.Do(ctx, "POST", pushBase+"user_apns/save", pushInput(0, appleKey(t)), nil))
	in := api.PushRegistration{DeviceID: "account-installation-001", Platform: "android", Provider: "fcm", Enabled: true, Token: strings.Repeat("a", 64)}
	register := func() error { return c.Do(ctx, "POST", root+"/push/register", in, nil) }
	in.Thread = "foreign"
	expect(t, register() != nil, "accepted arbitrary recipient")
	in.Thread = ""
	must(t, register())
	must(t, register())
	noticeCount(t, f, "SELECT count(*) FROM notification_clients", 0)
	noticeCount(t, f, "SELECT count(*) FROM support_threads", 0)
	noticeCount(t, f, "SELECT count(*) FROM push_devices", 1)
	event("android")
	expect(t, len(mock.payloads) == 1 && strings.Contains(mock.payloads[0], "notification") && strings.Contains(mock.payloads[0], "messageId"), "missing FCM")
	in.Provider = "apns"
	in.Environment = "sandbox"
	in.Platform = "tvos"
	must(t, register())
	event("television")
	expect(t, len(mock.payloads) == 2 && strings.Contains(mock.payloads[1], "badge") && !strings.Contains(mock.payloads[1], "alert"), "television should receive badge")
	in.Platform = "ios"
	must(t, register())
	event("ios")
	expect(t, len(mock.payloads) == 3 && strings.Contains(mock.payloads[2], "alert") && !strings.Contains(mock.payloads[2], mail) && !strings.Contains(mock.payloads[2], "通知测试"), "missing APNs or private data")
	noticeExec(t, f, `UPDATE devices SET revoked=true WHERE account_id=(SELECT id FROM accounts WHERE email=$1)`, mail)
	event("revoked")
	expect(t, len(mock.payloads) == 3, "push after revocation")
}
func TestNoticeNativeOfflineFallback(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	c := f.device(t)
	_, err := c.Login(ctx, mail, pass, "linux")
	must(t, err)
	must(t, c.Do(ctx, "POST", "/v1/account/notifications/sync", map[string]any{"local": true, "platform": "linux"}, nil))
	now := time.Now().Unix()
	noticeExec(t, f, `INSERT INTO notification_rules VALUES('system.test',1,'{"enabled":true,"channels":["inbox","push","mail"],"mode":"priority"}',0)`)
	noticeExec(t, f, "SELECT notify_enqueue('system.test','offline',id,'{}',$1) FROM accounts WHERE email=$2", now, mail)
	m := &noticeMailer{}
	f.svc.Mailer = m
	noticeDrain(t, f, now+10)
	expect(t, m.sent.Load() == 0, "fallback before delivery window")
	noticeDrain(t, f, now+131)
	expect(t, m.sent.Load() == 1, "offline endpoint prevented fallback")
}
