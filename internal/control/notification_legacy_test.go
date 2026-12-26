package control_test

import (
	"strings"
	"testing"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/control"
	"fastcat.local/platform/sdk/client"
)

func TestNoticeUpgradeLegacyPreferences(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	m := &noticeMailer{}
	f.svc.Mailer = m
	mock := testPushConfig(t, f)
	member := f.device(t)
	_, err := member.Login(ctx, mail, pass, "iOS")
	must(t, err)
	desk, _ := f.staffAccount(t, "legacydesk", "support")
	var thread api.Thread
	must(t, member.Do(ctx, "POST", "/v1/support/open", nil, &thread))
	must(t, member.Do(ctx, "POST", "/v1/support/send", api.ChatPost{Thread: thread.ID, Key: "question", Text: "question"}, nil))
	must(t, desk.Do(ctx, "POST", "/v1/admin/support/"+thread.ID+"/claim", nil, nil))
	must(t, f.admin.Do(ctx, "POST", pushBase+"user_apns/save", pushInput(0, appleKey(t)), nil))
	_, err = (client.SupportPush{Client: member}).Register(ctx, api.PushRegistration{DeviceID: "registered-device-001", Thread: thread.ID, Token: strings.Repeat("aa", 32), Provider: "apns", Enabled: true})
	must(t, err)
	must(t, desk.Do(ctx, "POST", "/v1/admin/support/send", api.ChatPost{Thread: thread.ID, Key: "reply", Text: "reply"}, nil))
	mailJob := func(key string) {
		noticeExec(t, f, `INSERT INTO member_messages(id,subject,body,account_id) SELECT $1,'提醒','text',id FROM accounts WHERE email=$2`, key, mail)
	}
	mailJob("previous1")
	noticeCount(t, f, "SELECT count(*) FROM push_jobs WHERE state='queued'", 1)
	type M = map[string]any
	prefs := func(rev int, in M) {
		t.Helper()
		in["language"] = "zh"
		must(t, member.Do(ctx, "POST", "/v1/account/notifications/preferences", M{"revision": rev, "preferences": in}, nil))
	}
	minute := int(time.Now().Unix() / 60 % 1440)
	prefs(0, M{"quietStart": (minute + 1430) % 1440, "quietEnd": (minute + 10) % 1440})
	must(t, f.svc.DispatchMemberForTest(ctx))
	claimed, err := control.ProcessOnePush(f.svc, ctx)
	must(t, err)
	expect(t, claimed, "previous notification not claimed")
	noticeCount(t, f, "SELECT count(*) FROM push_jobs WHERE state='queued' AND code='QUIET_HOURS' AND attempts=0", 1)
	noticeCount(t, f, "SELECT count(*) FROM member_messages WHERE attempts=0 AND due>now()+interval '5 min'", 1)
	prefs(1, M{"disabled": []string{"push", "mail"}})
	noticeExec(t, f, "UPDATE push_jobs SET due=0;UPDATE member_messages SET due=now()")
	must(t, f.svc.DispatchMemberForTest(ctx))
	_, err = control.ProcessOnePush(f.svc, ctx)
	must(t, err)
	noticeCount(t, f, "SELECT count(*) FROM notification_legacy WHERE state='skipped' AND source IN ('push','mail')", 2)
	prefs(2, M{})
	mailJob("previous2")
	noticeExec(t, f, "UPDATE accounts SET email='new@example.invalid' WHERE email=$1", mail)
	must(t, f.svc.DispatchMemberForTest(ctx))
	expect(t, len(mock.payloads) == 0 && m.sent.Load() == 0, "legacy notification sent")
}

func TestNoticeUpgradePushLink(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	now := time.Now().Unix()
	type M = map[string]any
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/notifications/rule", M{"kind": "system.test", "rule": M{"enabled": true, "mode": "parallel", "channels": []string{"push"}}}, nil))
	noticeExec(t, f, "SELECT notify_enqueue('system.test','push',id,'{}',$1) FROM accounts WHERE email=$2", now, mail)
	noticeDrain(t, f, now)
	noticeCount(t, f, "SELECT count(*) FROM notification_messages m JOIN notification_events e ON e.id=m.event_id WHERE e.ref='push' AND visible", 1)
	noticeCount(t, f, "SELECT count(*) FROM notification_deliveries d JOIN notification_messages m ON m.id=d.message_id JOIN notification_events e ON e.id=m.event_id WHERE e.ref='push' AND channel='inbox' AND state='accepted'", 1)
}
