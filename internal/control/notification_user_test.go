package control_test

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"fastcat.local/platform/api"
)

func TestNoticeUserLifecycle(t *testing.T) {
	x := sale(t)
	f := x.fixture
	ctx := t.Context()
	now := time.Now().Unix()
	x.adminPost("registration", map[string]any{"enabled": true, "revision": 0})
	c := f.device(t)
	must(t, c.Do(ctx, "POST", "/v1/auth/register", api.Signup{Email: "new-notice@example.invalid", Password: pass}, nil))
	_, err := c.Login(ctx, "new-notice@example.invalid", pass, "login")
	must(t, err)
	_, err = c.Login(ctx, "new-notice@example.invalid", pass, "login")
	must(t, err)
	noticeCount(t, f, "SELECT count(*) FROM notification_events WHERE kind='account.welcome'", 1)
	noticeCount(t, f, "SELECT count(*) FROM notification_events WHERE kind='account.device'", 2)
	o := x.purchase("silver", 1, "notify-purchase")
	noticeDrain(t, f, time.Now().Unix()+1)
	noticeCount(t, f, "SELECT count(*) FROM notification_messages WHERE resource=$1 AND body LIKE '%30.00%'", 1, o.ID)
	noticeCount(t, f, "SELECT count(*) FROM notification_events WHERE kind='plan.changed'", 1)
	noticeCount(t, f, "SELECT count(*) FROM notification_events WHERE kind='plan.changed' AND outcome='merged'", 1)
	noticeCount(t, f, "SELECT count(*) FROM notification_messages m JOIN notification_events e ON e.id=m.event_id WHERE e.kind='plan.changed'", 0)
	noticeExec(t, f, "UPDATE devices SET revoked=true WHERE account_id=(SELECT id FROM accounts WHERE email=$1)", mail)
	noticeExec(t, f, "UPDATE accounts SET email='new@example.invalid' WHERE email=$1", mail)
	noticeCount(t, f, "SELECT count(*) FROM notification_events WHERE kind IN ('account.revoked','account.security')", 2)
	noticeCount(t, f, "SELECT count(*) FROM notification_events WHERE fields::text LIKE '%@%' OR fields::text LIKE '%secret%'", 0)
	must(t, x.svc.ScanUserNotices(ctx, now))
}
func TestNoticeUserThresholds(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	now := time.Now().Unix()
	m := &noticeMailer{}
	f.svc.Mailer = m
	noticeExec(t, f, `UPDATE accounts SET expires=$1::bigint+259200,used=1000000000 WHERE email=$2`, now, mail)
	noticeExec(t, f, `INSERT INTO notification_rules VALUES('plan.expiring',1,'{"channels":["inbox","mail"],"enabled":true,"mode":"parallel"}',0),
 ('traffic.low',1,'{"channels":["inbox","mail"],"enabled":true,"mode":"parallel"}',0)`)
	scan := func(ts int64) {
		must(t, f.svc.ScanUserNotices(ctx, ts))
		must(t, f.svc.ScanUserNotices(ctx, ts))
		noticeDrain(t, f, ts)
	}
	scan(now)
	expect(t, m.sent.Load() == 2, "first threshold")
	scan(now + 60)
	expect(t, m.sent.Load() == 2, "repeated threshold")
	noticeExec(t, f, `INSERT INTO mail_reminded SELECT id,'expire',expires FROM accounts WHERE email=$1`, mail)
	scan(now + 2*86400)
	expect(t, m.sent.Load() == 2, "legacy reminder repeated")
	noticeCount(t, f, "SELECT count(*) FROM notification_deliveries WHERE code='ALREADY_QUEUED'", 1)
	noticeExec(t, f, "UPDATE accounts SET used=1073741824 WHERE email=$1", mail)
	scan(now + 2*86400 + 1)
	noticeCount(t, f, "SELECT count(*) FROM notification_events WHERE kind='traffic.empty'", 1)
	noticeExec(t, f, "UPDATE accounts SET used=0,period=period+1 WHERE email=$1", mail)
	scan(now + 2*86400 + 2)
	noticeCount(t, f, "SELECT count(*) FROM notification_events WHERE kind='traffic.reset'", 1)
	scan(now + 3*86400)
	scan(now + 3*86400 + 30)
	noticeCount(t, f, "SELECT count(*) FROM notification_events WHERE kind='plan.expired'", 1)
}
func TestNoticeUserTelegram(t *testing.T) {
	mockCloud(t)
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	c := f.device(t)
	_, err := c.Login(ctx, mail, pass, "private")
	must(t, err)
	now := time.Now().Unix()
	type M = map[string]any
	var bot int64
	must(t, f.admin.Do(ctx, "POST", cloudDesk+"notify-channel-save", M{"enabled": true, "token": "123456:test-only-never-send-bot-credential", "name": "member", "chat_id": "-20001"}, &bot))
	var command, last string
	hook := true
	calls := 0
	f.svc.TelegramTransport = noticeHTTP(func(r *http.Request) (*http.Response, error) {
		var out string
		switch {
		case strings.HasSuffix(r.URL.Path, "/getWebhookInfo"):
			out = `{"url":""}`
			if hook {
				out = `{"url":"https://existing.invalid"}`
			}
		case strings.HasSuffix(r.URL.Path, "/getMe"):
			out = `{"id":123456,"username":"fastcat_test_bot","is_bot":true}`
		case strings.HasSuffix(r.URL.Path, "/getUpdates"):
			out = command
		case strings.HasSuffix(r.URL.Path, "/sendMessage"):
			calls++
			raw, err := io.ReadAll(r.Body)
			must(t, err)
			last = string(raw)
			if strings.Contains(last, mail) || strings.Contains(last, "start=") {
				t.Fatal("private data in reply")
			}
			out = "true"
		default:
			t.Fatal("unexpected method")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true,"result":` + out + "}"))}, nil
	})
	enable := func() error {
		return f.admin.Do(ctx, "POST", "/v1/admin/notifications/bot", M{"confirmed": true, "id": bot}, nil)
	}
	expect(t, enable() != nil, "replaced old webhook")
	hook = false
	must(t, enable())
	link := func() string {
		var v struct{ URL string }
		must(t, c.Do(ctx, "POST", "/v1/account/telegram/link", M{"confirmed": true}, &v))
		u, err := url.Parse(v.URL)
		must(t, err)
		expect(t, u.Host == "t.me" && u.Path == "/fastcat_test_bot", "invalid link")
		return u.Query().Get("start")
	}
	token := link()
	noticeCount(t, f, "SELECT count(*) FROM notification_link_tokens WHERE digest=$1", 0, token)
	poll := func(i int, kind, msg string) {
		command = fmt.Sprintf(`[{"update_id":%d,"message":{"date":%d,"from":{"id":123},"chat":{"id":123,"type":%q},"text":%q}}]`, i, now, kind, msg)
		must(t, f.svc.PollTelegram(ctx, now+int64(i)*5))
	}
	poll(1, "group", "/start "+token)
	expect(t, calls == 0, "group handled")
	poll(2, "private", "/start "+token)
	noticeCount(t, f, "SELECT count(*) FROM notification_bindings WHERE chat='123'", 1)
	noticeExec(t, f, `UPDATE platform_origins SET urls='{"member":"https://member.example.invalid"}'`)
	for i, row := range [][2]string{{"/help", "/plan"}, {"/plan", "到期时间"}, {"/orders", "待支付"}, {"/renew", "tab=shop"}, {"/support", "tab=help"}, {"/settings", "tab=account"}, {"/devices", "授权设备"}, {"/traffic", "本周期"}, {"/inbox", "未读"}, {"/traffic 3", "/help"}} {
		poll(3+i, "private", row[0])
		if !strings.Contains(last, row[1]) {
			t.Fatalf("missing command reply for %s", row[0])
		}
	}
	poll(13, "private", "/unbind")
	poll(14, "private", "/traffic")
	if !strings.Contains(last, "绑定链接") {
		t.Fatal("data after unlink")
	}
	poll(15, "private", "/start "+token)
	noticeCount(t, f, "SELECT count(*) FROM notification_bindings", 0)
	token = link()
	noticeExec(t, f, "UPDATE notification_link_tokens SET expires=0")
	poll(16, "private", "/start "+token)
	noticeCount(t, f, "SELECT count(*) FROM notification_bindings", 0)
	token = link()
	noticeExec(t, f, "UPDATE sessions SET revoked=true")
	poll(17, "private", "/start "+token)
	noticeCount(t, f, "SELECT count(*) FROM notification_bindings", 0)
}
func TestNoticeUserReadAndIsolation(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	c := f.device(t)
	_, err := c.Login(ctx, mail, pass, "private")
	must(t, err)
	member := api.NewAccount{Email: "other-notice@example.invalid", Password: pass, Plan: "test", Expires: time.Now().Unix() + 10000}
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/accounts", member, nil))
	other := f.device(t)
	_, err = other.Login(ctx, member.Email, pass, "other")
	must(t, err)
	noticeDrain(t, f, time.Now().Unix()+2)
	root := "/v1/account/notifications"
	var feed struct {
		Unread int
		Items  []struct {
			ID       int64
			Read     int64
			Received int64
			Kind     string
		}
	}
	must(t, c.Do(ctx, "GET", root, nil, &feed))
	expect(t, feed.Unread == 1 && len(feed.Items) == 1 && feed.Items[0].Kind == "account.device", "wrong inbox")
	key := feed.Items[0].ID
	receipt := map[string]any{"ids": []int64{key}, "read": true}
	must(t, other.Do(ctx, "POST", root+"/receipt", receipt, nil))
	must(t, c.Do(ctx, "GET", root, nil, &feed))
	expect(t, feed.Unread == 1 && feed.Items[0].Received == 0, "cross-user read")
	receipt["read"] = false
	must(t, c.Do(ctx, "POST", root+"/receipt", receipt, nil))
	must(t, c.Do(ctx, "GET", root, nil, &feed))
	expect(t, feed.Unread == 1 && feed.Items[0].Received > 0, "receipt marked read")
	receipt["read"] = true
	must(t, c.Do(ctx, "POST", root+"/receipt", receipt, nil))
	must(t, c.Do(ctx, "GET", root, nil, &feed))
	expect(t, feed.Unread == 0 && feed.Items[0].Read > 0, "not read")
	prefs := map[string]any{"revision": 0, "preferences": map[string]any{"language": "en", "disabled": []string{"telegram"}, "muted": []string{"system.test"}}}
	must(t, c.Do(ctx, "POST", root+"/preferences", prefs, nil))
	expect(t, c.Do(ctx, "POST", root+"/preferences", prefs, nil) != nil, "stale preference")
	noticeExec(t, f, `SELECT notify_enqueue('system.test','muted',id,'{}') FROM accounts WHERE email=$1`, mail)
	noticeDrain(t, f, time.Now().Unix()+2)
	noticeCount(t, f, "SELECT count(*) FROM notification_events WHERE ref='muted' AND outcome='suppressed'", 1)
}

func TestNoticeEarlyWindow(t *testing.T) {
	f := newFixture(t, time.Minute)
	now := time.Now().Unix()
	noticeExec(t, f, "UPDATE accounts SET expires=$1::bigint+604800,used=900000000 WHERE email=$2", now, mail)
	for _, kind := range []string{"traffic.low", "plan.expiring"} {
		noticeExec(t, f, `INSERT INTO notification_rules VALUES($1,1,'{"channels":["inbox","mail"],"enabled":true,"mode":"parallel"}',0)`, kind)
	}
	for i := 0; i < 2; i++ {
		must(t, f.svc.ScanUserNotices(t.Context(), now))
		noticeDrain(t, f, now)
	}
	noticeCount(t, f, "SELECT count(*) FROM notification_messages m JOIN notification_events e ON m.event_id=e.id WHERE e.fields->>'early'='yes' AND visible", 2)
	noticeCount(t, f, "SELECT count(*) FROM notification_deliveries WHERE channel='mail'", 0)
}

func TestNoticeUserSilenceAndWork(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	c, staff := f.staffAccount(t, "isolatedseat", "support")
	must(t, c.Do(ctx, "POST", "/v1/admin/inbox/preferences", map[string]any{"revision": 0, "preferences": map[string]any{"language": "zh", "disabled": []string{"mail"}}}, nil))
	noticeCount(t, f, "SELECT count(*) FROM notification_preferences WHERE account_id='work/'||$1::text", 1, staff.ID)
	noticeCount(t, f, "SELECT count(*) FROM notification_preferences WHERE account_id=$1", 0, staff.ID)
	noticeExec(t, f, `INSERT INTO notification_preferences SELECT id,1,'{"muted":["order.paid"]}'::jsonb FROM accounts WHERE email=$1`, mail)
	noticeExec(t, f, `INSERT INTO notification_rules VALUES('order.paid',1,'{"enabled":true,"channels":["inbox","mail"],"mode":"parallel"}',0)`)
	noticeExec(t, f, `SELECT notify_enqueue('order.paid','quiet-payment',id,'{}') FROM accounts WHERE email=$1`, mail)
	noticeDrain(t, f, time.Now().Unix()+2)
	noticeCount(t, f, `SELECT count(*) FROM notification_messages m JOIN notification_events e ON m.event_id=e.id WHERE e.ref='quiet-payment' AND m.visible`, 1)
	noticeCount(t, f, "SELECT count(*) FROM notification_deliveries WHERE channel='mail'", 0)
}

func TestNoticeWorkMigration(t *testing.T) {
	f := newFixture(t, time.Minute)
	_, staff := f.staffAccount(t, "migseat", "support")
	noticeExec(t, f, "DELETE FROM notification_schedules WHERE name='work-preferences-v1'")
	noticeExec(t, f, `INSERT INTO notification_preferences(account_id,revision,config) VALUES($1,3,'{"language":"en","disabled":["mail"]}')`, staff.ID)
	check := func() {
		must(t, f.svc.Migrate(t.Context()))
		noticeCount(t, f, `SELECT count(*) FROM notification_preferences WHERE account_id='work/'||$1::text AND revision=3 AND (config->'disabled')?'mail'`, 1, staff.ID)
	}
	check()
	noticeExec(t, f, "UPDATE notification_preferences SET revision=4 WHERE account_id=$1", staff.ID)
	check()
}
