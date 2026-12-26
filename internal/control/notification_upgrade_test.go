package control_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// Recreate a previous-version data set *without* the capture triggers. Verify
// the upgrade against a byte fingerprint of each business and credential row.
func TestNoticeUpgrade(t *testing.T) {
	mockCloud(t)
	x := sale(t)
	f := x.fixture
	ctx := t.Context()
	now := time.Now().Unix()
	type data = map[string]any
	const token = "123456:temporary-test-key-for-isolated-testing"
	call := func(action string, in data, out any) {
		t.Helper()
		must(t, f.admin.Do(ctx, "POST", cloudDesk+"notify-"+action, in, out))
	}
	var ch, src int
	call("channel-save", data{"enabled": true, "name": "渠道", "chat_id": "-10019", "token": token}, &ch)
	call("source-save", data{"enabled": true, "name": "来源", "channel_id": ch}, &src)
	var path string
	call("source-access", data{"id": src, "confirmed": true}, &path)
	r, err := f.server.Client().Post(f.server.URL+path, "application/json", strings.NewReader(`{"id":"alert-fixture","status":"OCCURRED","note":"do-not-copy"}`))
	must(t, err)
	r.Body.Close()
	expect(t, r.StatusCode == 200, "hook")
	cfg := data{"host": "smtp.example.org", "port": 465, "username": "me", "encryption": "ssl", "from": "ops@example.org", "name": "FastCat", "template": "classic", "expire": true, "traffic": true, "coupon": true}
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/mail/save", data{"revision": 0, "enabled": true, "settings": cfg, "password": "sample-secret-123"}, nil))
	noticeExec(t, f, `
 ALTER TABLE marketing_events DISABLE TRIGGER notify_reward;
 ALTER TABLE member_messages DISABLE TRIGGER legacy_notice_mail;
 ALTER TABLE push_jobs DISABLE TRIGGER legacy_notice_push;
 ALTER TABLE notices DISABLE TRIGGER legacy_notice_webhook;
 DELETE FROM notification_upgrade WHERE step='legacy-v1';
 UPDATE push_channels SET overridden=true,enabled=false,revision=2,sealed='old-cipher' WHERE channel='user_fcm';
 INSERT INTO notices(id,topic,ref,audience,created,state,attempts) VALUES('prior','message','do-not-copy','admin',7,'sent',2)`)
	noticeExec(t, f, `INSERT INTO marketing_events(account_id,topic,reference,title,body,created,read_at)
 SELECT a.id,'gift','do-not-copy-'||i,'旧消息','奖励',i,CASE WHEN i=1 THEN 5 ELSE 0 END
 FROM accounts a CROSS JOIN generate_series(1,2) i WHERE email=$1`, mail)
	noticeExec(t, f, `INSERT INTO member_messages(id,subject,body,account_id) SELECT 'old-manual','old subject','do-not-copy',id FROM accounts WHERE email=$1`, mail)
	noticeExec(t, f, `INSERT INTO mail_reminded(account_id,kind,cycle) SELECT id,'expire',1234 FROM accounts WHERE email=$1`, mail)
	noticeExec(t, f, `INSERT INTO support_threads(id,account_id) SELECT 'previous',id FROM accounts WHERE email=$1`, mail)
	noticeExec(t, f, `
 INSERT INTO support_messages(thread_id,actor,from_staff,sender,body,op_key,fingerprint,created)
 VALUES('previous','staff',true,'客服','do-not-copy','a','b',1);
 INSERT INTO push_devices(binding,installation,token_digest,channel,owner,session_digest,sealed,environment,language,enabled,last_seen)
 VALUES('old','unique','digest','user_fcm','a','b','cipher','production','zh',true,1);
 INSERT INTO push_jobs(seq,binding,state,attempts,due,created) SELECT seq,'old','failed',4,9,3 FROM support_messages WHERE thread_id='previous'`)
	// Production re-creates its own triggers on every schema upgrade.
	fingerprint := func() string {
		t.Helper()
		var result string
		for _, table := range []string{"accounts", "orders", "mail_channel", "mail_reminded", "member_messages", "marketing_events", "push_channels", "push_devices", "push_jobs", "notices", "cloud_desk"} {
			var sum string
			must(t, f.db.QueryRow(ctx, `SELECT encode(sha256(convert_to(coalesce(string_agg(to_jsonb(r)::text, '' ORDER BY to_jsonb(r)::text),''),'UTF8')),'hex') FROM `+table+` r`).Scan(&sum))
			result += sum
		}
		return result
	}
	before := fingerprint()
	history := func() string {
		t.Helper()
		var raw json.RawMessage
		must(t, f.admin.Do(ctx, "POST", "/v1/admin/notifications/legacy", data{}, &raw))
		for _, v := range []string{token, "do-not-copy", "cipher", "chat_id", mail, "old-manual", "sample-secret", "-10019"} {
			expect(t, !strings.Contains(string(raw), v), "metadata leak")
		}
		return string(raw)
	}
	for range 2 {
		must(t, f.svc.Migrate(ctx))
		h := history()
		expect(t, strings.Contains(h, `"synced":true`), "bot not synced")
		expect(t, before == fingerprint(), "business data or settings modified")
		noticeCount(t, f, `SELECT count(*) FROM notification_legacy WHERE
   source='mail' AND state='queued' AND kind='manual' OR source='mail' AND state='unknown' AND kind='expire'
   OR source='push' AND state='failed' AND member IS NOT NULL OR source='webhook' AND state='accepted'
   OR source='telegram' AND state='queued' AND kind='external'`, 5)
		noticeCount(t, f, "SELECT count(*) FROM notification_events WHERE outcome='archive' AND fields::text NOT LIKE '%do-not-copy%'", 2)
		noticeCount(t, f, "SELECT count(*) FROM notification_messages WHERE reward_id IS NOT NULL AND read_at=5", 1)
		noticeCount(t, f, "SELECT count(*) FROM notification_messages WHERE reward_id IS NOT NULL AND read_at=0", 1)
		noticeDrain(t, f, now+2)
		noticeCount(t, f, "SELECT count(*) FROM notification_deliveries d JOIN notification_messages m ON m.id=d.message_id WHERE m.reward_id IS NOT NULL", 0)
	}
	expect(t, x.user.Do(ctx, "POST", "/v1/admin/notifications/legacy", data{}, nil) != nil, "member read archive")
	var stats struct{ Archived int }
	must(t, f.admin.Do(ctx, "GET", "/v1/admin/notifications/status", nil, &stats))
	expect(t, stats.Archived == 2, "archive overview")
	call("process", data{}, nil)
	history()
	noticeCount(t, f, "SELECT count(*) FROM notification_legacy WHERE source='telegram' AND state='accepted' AND attempts=1 AND updated>=created", 1)
	noticeExec(t, f, "DELETE FROM push_devices WHERE binding='old';UPDATE mail_channel SET revision=0,enabled=false")
	f.svc.Mailer = &noticeMailer{}
	must(t, f.svc.DispatchMemberForTest(ctx))
	noticeCount(t, f, "SELECT count(*) FROM notification_legacy WHERE source='mail' AND kind='manual' AND state='accepted' AND attempts=1", 1)
	noticeCount(t, f, "SELECT count(*) FROM notification_legacy WHERE source='push' AND state='failed'", 1)
}
