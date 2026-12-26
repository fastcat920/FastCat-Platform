package control_test

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

func expandNotices(t *testing.T, f *fixture, now int64) {
	t.Helper()
	for range 100 {
		found, err := f.svc.ExpandOneNotice(t.Context(), now)
		must(t, err)
		if !found {
			return
		}
	}
	t.Fatal("outbox not drained")
}

func TestNoticeRecoveryOutbox(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	now := time.Now().Unix()
	m := &noticeMailer{}
	f.svc.Mailer = m
	noticeExec(t, f, `INSERT INTO notification_rules VALUES('system.test',1,'{"enabled":true,"channels":["inbox","mail","telegram"],"mode":"priority"}',0);
 SELECT notify_enqueue('system.test','bad-structure',id,'{"nested":{"sample":1}}',1) FROM accounts;
 SELECT notify_enqueue('system.test','bad-type',id,'{"incident":"invalid"}',2) FROM accounts;
 SELECT notify_enqueue('not.supported','version',id,'{}',3) FROM accounts`)
	emit := func(key string, ts int64) {
		t.Helper()
		noticeExec(t, f, `SELECT notify_enqueue('system.test',$1,id,'{}',$2) FROM accounts WHERE email=$3`, key, ts, mail)
		expandNotices(t, f, now)
	}
	emit("old", now-86401)
	noticeDrain(t, f, now)
	noticeCount(t, f, "SELECT count(*) FROM notification_events WHERE outcome='invalid'", 2)
	noticeCount(t, f, "SELECT count(*) FROM notification_events WHERE outcome='unsupported'", 1)
	noticeCount(t, f, "SELECT count(*) FROM notification_deliveries WHERE code='EXPIRED' AND channel='mail'", 1)
	// Simulate a process exiting both before and after a request may have left.
	expire := func(code string) int64 {
		t.Helper()
		var id int64
		must(t, f.db.QueryRow(ctx, `WITH gone AS (
    UPDATE notification_deliveries SET state='sending',lease='gone',attempts=1,due=$1,code=$2
    WHERE channel='mail' AND state='queued' RETURNING id)
    INSERT INTO notification_attempts(delivery_id,attempt,started,state) SELECT id,1,$1::bigint-120,'sending' FROM gone RETURNING delivery_id`, now, code).Scan(&id))
		return id
	}
	emit("safe", now)
	safe := expire("PREFLIGHT")
	noticeDrain(t, f, now)
	noticeCount(t, f, "SELECT count(*) FROM notification_deliveries WHERE id=$1 AND state='accepted' AND attempts=2", 1, safe)
	emit("ambiguous", now)
	uncertain := expire("IN_FLIGHT")
	noticeDrain(t, f, now)
	noticeDrain(t, f, now+500)
	noticeCount(t, f, "SELECT count(*) FROM notification_deliveries WHERE id=$1 AND state='unknown' AND code='CHECK_PROVIDER'", 1, uncertain)
	expect(t, m.sent.Load() == 1, "automatic duplicate")
	input := map[string]any{"id": uncertain, "attempts": 1}
	retry := func() error { return f.admin.Do(ctx, "POST", "/v1/admin/notifications/retry", input, nil) }
	expect(t, retry() != nil, "without confirmation")
	input["confirmed"] = true
	must(t, retry())
	expect(t, retry() != nil, "stale retry")
	noticeDrain(t, f, now+5)
	expect(t, m.sent.Load() == 2, "one confirmed resend expected")
	noticeCount(t, f, "SELECT count(*) FROM notification_attempts WHERE delivery_id=$1 AND state='unknown' AND finished>0", 1, uncertain)
	// Changing an email must not reroute delayed notices for the previous one.
	emit("before-change", now)
	noticeExec(t, f, "UPDATE accounts SET email='other@example.invalid' WHERE email=$1", mail)
	noticeDrain(t, f, now+10)
	noticeCount(t, f, "SELECT count(*) FROM notification_deliveries WHERE code='ADDRESS_CHANGED'", 1)
	expect(t, m.sent.Load() == 2, "old mail leaked")
}

func TestNoticeRecoveryPoisonRule(t *testing.T) {
	f := newFixture(t, time.Minute)
	now := time.Now().Unix() + 2
	noticeDrain(t, f, now)
	noticeExec(t, f, `INSERT INTO notification_rules VALUES('system.test',1,'{"enabled":"broken"}',0)`)
	for _, k := range []string{"system.test", "account.security"} {
		noticeExec(t, f, `SELECT notify_enqueue($1,'unblocked',id,'{}',$2) FROM accounts WHERE email=$3`, k, now, mail)
	}
	found, err := f.svc.ExpandOneNotice(t.Context(), now)
	expect(t, found && err != nil, "broken saved rule accepted")
	noticeDrain(t, f, now)
	noticeCount(t, f, `SELECT count(*) FROM notification_events WHERE ref='unblocked' AND outcome='retrying' AND processed=0`, 1)
	noticeCount(t, f, `SELECT count(*) FROM notification_messages m JOIN notification_events e ON m.event_id=e.id WHERE e.ref='unblocked' AND e.kind='account.security'`, 1)
	noticeExec(t, f, `UPDATE notification_rules SET config='{"enabled":true,"channels":["inbox"],"mode":"parallel"}',revision=2 WHERE kind='system.test'`)
	noticeDrain(t, f, now+31)
	noticeDrain(t, f, now+62)
	noticeCount(t, f, `SELECT count(*) FROM notification_messages m JOIN notification_events e ON m.event_id=e.id WHERE e.ref='unblocked' AND e.kind='system.test'`, 1)
}

func TestNoticeRecoveryGroupAliases(t *testing.T) {
	mockCloud(t)
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	now := time.Now().Unix()
	type data = map[string]any
	save := func(id int, chat string, topic int) int {
		t.Helper()
		payload := data{"name": "测试组", "enabled": true, "chat_id": chat, "thread_id": topic}
		if id == 0 {
			payload["token"] = "123456:temporary-test-key-for-isolated-testing"
		} else {
			payload["id"] = id
		}
		must(t, f.admin.Do(ctx, "POST", cloudDesk+"notify-channel-save", payload, &id))
		return id
	}
	first, second, other := save(0, "-10012", 3), save(0, "-10012", 3), save(0, "-10012", 4)
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/notifications/rule", data{"kind": "ops.upgrade", "rule": data{
		"enabled": true, "channels": []string{"telegram"}, "mode": "parallel", "groups": []int{first, second, other}}}, nil))
	sent := 0
	f.svc.TelegramTransport = noticeHTTP(func(r *http.Request) (*http.Response, error) {
		sent++
		raw, _ := io.ReadAll(r.Body)
		expect(t, strings.Contains(string(raw), "-10012"), "old notification delivered to new group")
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true}`))}, nil
	})
	emit := func(key string) {
		noticeExec(t, f, `SELECT notify_enqueue('ops.upgrade',$1,'','{}',$2)`, key, now)
		expandNotices(t, f, now)
	}
	emit("first")
	noticeDrain(t, f, now)
	expect(t, sent == 2, "duplicate or missing group/topic")
	emit("delayed")
	save(first, "-10088", 3)
	noticeDrain(t, f, now)
	expect(t, sent == 3, "misrouted or duplicate group")
	noticeCount(t, f, "SELECT count(*) FROM notification_deliveries WHERE code='ADDRESS_CHANGED'", 1)
	noticeCount(t, f, "SELECT count(*) FROM notification_deliveries d WHERE to_jsonb(d)::text LIKE '%-10012%'", 0)
}

func TestNoticeRecoveryUnknownStopsFallback(t *testing.T) {
	mockCloud(t)
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	now := time.Now().Unix()
	var bot int64
	must(t, f.admin.Do(ctx, "POST", cloudDesk+"notify-channel-save", map[string]any{"name": "通知测试", "enabled": true, "token": "123456:test-only-never-send-bot-credential", "chat_id": "-10019"}, &bot))
	noticeExec(t, f, "UPDATE notification_service_bot SET bot=$1,identity_id=123456", bot)
	noticeExec(t, f, "INSERT INTO notification_bindings SELECT id,$1,'30017',9,123456 FROM accounts WHERE email=$2", bot, mail)
	noticeExec(t, f, `INSERT INTO notification_rules VALUES('system.test',1,'{"enabled":true,"channels":["inbox","telegram","mail"],"mode":"unread","delay":30}',0)`)
	m := &noticeMailer{}
	f.svc.Mailer = m
	started, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	f.svc.TelegramTransport = noticeHTTP(func(r *http.Request) (*http.Response, error) {
		once.Do(func() { close(started) })
		select {
		case <-release:
		case <-r.Context().Done():
		}
		return nil, errors.New("mock connection broken")
	})
	noticeExec(t, f, `SELECT notify_enqueue('system.test','unknown',id,'{}',$1) FROM accounts WHERE email=$2`, now, mail)
	expandNotices(t, f, now)
	done := make(chan error, 1)
	go func() { _, err := f.svc.DeliverOneNotice(ctx, now+100); done <- err }()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("not called")
	}
	ok, err := f.svc.DeliverOneNotice(ctx, now+101)
	close(release)
	must(t, err)
	expect(t, !ok, "second transport started during first request")
	must(t, <-done)
	noticeDrain(t, f, now+301)
	expect(t, m.sent.Load() == 0, "another channel sent after unknown")
	noticeCount(t, f, "SELECT count(*) FROM notification_deliveries WHERE code='FALLBACK_NOT_NEEDED'", 1)
	noticeCount(t, f, "SELECT count(*) FROM notification_deliveries WHERE state='unknown'", 1)
}
