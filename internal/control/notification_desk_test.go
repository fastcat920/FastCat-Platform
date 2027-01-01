package control_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/client"
)

func TestNoticeDeskShiftAndEscalation(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	mam, admin := f.staffAccount(t, "adminduty", "manager")
	a, staff := f.staffAccount(t, "active", "support")
	b, other := f.staffAccount(t, "standby", "support")
	guest := f.guestClient(t)
	var th api.Thread
	must(t, guest.Do(ctx, "POST", "/v1/support/open", nil, &th))
	type M = map[string]any
	set := func(c client.Client, mode string, auto bool, rev int) {
		t.Helper()
		must(t, c.Do(ctx, "POST", "/v1/admin/support/duty", M{"mode": mode, "start": 540, "end": 1080, "capacity": 1, "autoAssign": auto, "revision": rev}, nil))
	}
	set(a, "on", false, 0)
	set(b, "off", false, 0)
	busy, busyStaff := f.staffAccount(t, "busy-other", "support")
	set(busy, "busy", true, 0)
	send := func(key string) {
		t.Helper()
		must(t, guest.Do(ctx, "POST", "/v1/support/send", api.ChatPost{Thread: th.ID, Key: key, Text: "sensitive body"}, nil))
	}
	send("hello")
	send("second")
	now := time.Now().Unix() + 1
	noticeDrain(t, f, now)
	count := func(id, k string, n int) {
		t.Helper()
		noticeCount(t, f, `SELECT count(*) FROM notification_messages m JOIN notification_events e ON e.id=m.event_id WHERE m.recipient=$1 AND e.kind=$2 AND m.visible`, n, id, k)
	}
	count(staff.ID, "desk.new", 1)
	count(other.ID, "desk.new", 0)
	count(busyStaff.ID, "desk.new", 0)
	var feed json.RawMessage
	must(t, a.Do(ctx, "GET", "/v1/admin/inbox", nil, &feed))
	expect(t, !strings.Contains(string(feed), "sensitive"), "private conversation leaked")
	var initial struct {
		Unread int
		Items  []struct{ Kind string }
	}
	must(t, json.Unmarshal(feed, &initial))
	expect(t, initial.Unread == 0 && len(initial.Items) == 0, "new chat duplicated in staff inbox: %+v", initial)
	must(t, a.Do(ctx, "POST", "/v1/admin/support/"+th.ID+"/claim", nil, nil))
	noticeDrain(t, f, now+1)
	count(staff.ID, "desk.assignment", 1)
	count(staff.ID, "desk.new", 0)
	var first int64
	must(t, f.db.QueryRow(ctx, "SELECT waiting_since FROM notification_waiting WHERE thread_id=$1", th.ID).Scan(&first))
	scan := func(ts int64) { must(t, f.svc.ScanDeskNotices(ctx, ts)); noticeDrain(t, f, ts) }
	scan(first + 179)
	count(staff.ID, "desk.timeout", 0)
	scan(first + 180)
	count(staff.ID, "desk.timeout", 1)
	count(busyStaff.ID, "desk.timeout", 0)
	set(a, "off", false, 1)
	scan(first + 310)
	count(admin.ID, "desk.offline", 1)
	scan(first + 599)
	count(admin.ID, "desk.escalation", 0)
	scan(first + 600)
	scan(first + 610)
	count(admin.ID, "desk.escalation", 1)
	must(t, mam.Do(ctx, "GET", "/v1/admin/inbox", nil, &feed))
	expect(t, strings.Contains(string(feed), "desk.escalation") && !strings.Contains(string(feed), "sensitive"), "wrong admin scope")
	must(t, a.Do(ctx, "POST", "/v1/admin/support/send", api.ChatPost{Thread: th.ID, Key: "reply", Text: "reply"}, nil))
	noticeCount(t, f, "SELECT count(*) FROM notification_waiting", 0)
	set(b, "on", true, 1)
	another := f.guestClient(t)
	var next api.Thread
	must(t, another.Do(ctx, "POST", "/v1/support/open", nil, &next))
	must(t, another.Do(ctx, "POST", "/v1/support/send", api.ChatPost{Thread: next.ID, Key: "second", Text: "auto"}, nil))
	noticeDrain(t, f, now+3)
	count(other.ID, "desk.assignment", 1)
	noticeCount(t, f, "SELECT count(*) FROM support_threads WHERE id=$1 AND assigned=$2", 1, next.ID, other.ID)
}
func TestNoticeDeskPresenceAndHandoff(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	m := &noticeMailer{}
	f.svc.Mailer = m
	member := f.device(t)
	_, err := member.Login(ctx, mail, pass, "machine")
	must(t, err)
	a, staff := f.staffAccount(t, "deskactive", "support")
	b, _ := f.staffAccount(t, "deskbackup", "support")
	type M = map[string]any
	var th api.Thread
	must(t, member.Do(ctx, "POST", "/v1/support/open", nil, &th))
	for _, c := range []client.Client{a, b} {
		must(t, c.Do(ctx, "POST", "/v1/admin/support/duty", M{"mode": "on", "capacity": 3}, nil))
	}
	fsend := func(k string) {
		t.Helper()
		must(t, member.Do(ctx, "POST", "/v1/support/send", api.ChatPost{Thread: th.ID, Key: k, Text: "转人工"}, nil))
	}
	fsend("hello")
	now := time.Now().Unix() + 1
	noticeDrain(t, f, now)
	noticeCount(t, f, "SELECT count(*) FROM notification_messages m JOIN notification_events e ON e.id=m.event_id WHERE e.kind='desk.handoff'", 2)
	var handoff struct {
		Unread int
		Items  []json.RawMessage
	}
	must(t, a.Do(ctx, "POST", "/v1/admin/inbox/list", M{"before": 99999}, &handoff))
	expect(t, handoff.Unread == 0 && len(handoff.Items) == 0, "handoff repeated in inbox")
	must(t, a.Do(ctx, "POST", "/v1/admin/support/"+th.ID+"/claim", nil, nil))
	view := M{"thread": th.ID, "visible": true}
	must(t, a.Do(ctx, "POST", "/v1/admin/support/presence", view, nil))
	expect(t, b.Do(ctx, "POST", "/v1/admin/support/presence", view, nil) != nil, "unassigned view")
	fsend("viewing")
	noticeDrain(t, f, now+2)
	noticeCount(t, f, "SELECT count(*) FROM notification_messages WHERE recipient=$1 AND visible", 0, staff.ID)
	must(t, member.Do(ctx, "POST", "/v1/support/presence", view, nil))
	noticeExec(t, f, `INSERT INTO notification_rules VALUES('support.reply',1,'{"channels":["inbox","mail","push"],"mode":"parallel","enabled":true}',0)`)
	reply := func(key string) {
		must(t, a.Do(ctx, "POST", "/v1/admin/support/send", api.ChatPost{Thread: th.ID, Key: key, Text: "reply"}, nil))
	}
	reply("reply1")
	noticeDrain(t, f, now+3)
	expect(t, m.sent.Load() == 0, "visible customer notified")
	view["visible"] = false
	must(t, member.Do(ctx, "POST", "/v1/support/presence", view, nil))
	// A pre-upgrade mute must no longer suppress a background chat reply.
	noticeExec(t, f, `INSERT INTO notification_preferences(account_id,config,revision) SELECT id,'{"language":"zh","muted":["support.reply"]}',1 FROM accounts WHERE email=$1`, mail)
	reply("reply2")
	noticeDrain(t, f, now+4)
	expect(t, m.sent.Load() == 1, "background customer not notified")
	noticeCount(t, f, "SELECT count(*) FROM push_jobs", 0)
	var seq int64
	must(t, f.db.QueryRow(ctx, "SELECT max(seq) FROM support_messages").Scan(&seq))
	noticeExec(t, f, `INSERT INTO notification_deliveries(message_id,channel,endpoint,position,mode,state,due,updated)
SELECT id,'push','delayed-test',3,'parallel','queued',$2,$2 FROM notification_messages WHERE resource=$1 AND audience='user'`, th.ID, now+600)
	must(t, member.Do(ctx, "POST", "/v1/support/read", api.ChatRead{Thread: th.ID, Seq: seq}, nil))
	noticeCount(t, f, "SELECT count(*) FROM notification_messages WHERE resource=$1 AND audience='user' AND read_at>0", 1, th.ID)
	noticeCount(t, f, "SELECT count(*) FROM notification_deliveries WHERE endpoint='delayed-test' AND state='skipped' AND code='READ'", 1)
	noticeDrain(t, f, now+15)
	expect(t, m.sent.Load() == 1, "held reply notified after read")
	view["visible"] = true
	must(t, member.Do(ctx, "POST", "/v1/support/presence", view, nil))
	reply("missed")
	noticeDrain(t, f, now+16)
	noticeCount(t, f, "SELECT count(*) FROM notification_events WHERE processed=0 AND kind='support.reply' AND outcome='viewing'", 1)
	view["visible"] = false
	must(t, member.Do(ctx, "POST", "/v1/support/presence", view, nil))
	noticeDrain(t, f, now+27)
	expect(t, m.sent.Load() == 2, "unread reply lost on blur")
	view["visible"] = true
	must(t, member.Do(ctx, "POST", "/v1/support/presence", view, nil))
	reply("closed-app")
	noticeDrain(t, f, now+36)
	expect(t, m.sent.Load() == 2, "active app was notified")
	noticeDrain(t, f, now+78)
	expect(t, m.sent.Load() == 3, "unread reply lost on app termination")
}

func TestNoticeDeskNativeAssignment(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	mock := testPushConfig(t, f)
	type M = map[string]any
	must(t, f.admin.Do(ctx, "POST", pushBase+"staff_apns/save", pushInput(0, appleKey(t)), nil))
	first, actor := f.staffAccount(t, "recipient", "support")
	second, _ := f.staffAccount(t, "another", "support")
	for i, c := range []client.Client{first, second} {
		input := api.PushRegistration{DeviceID: "staff_installation_a" + strings.Repeat("b", i+1), Provider: "apns", Token: strings.Repeat([]string{"ab", "cd"}[i], 32), Enabled: true, Environment: "sandbox"}
		var status api.PushStatus
		must(t, c.Do(ctx, "POST", "/v1/admin/support/push/register", input, &status))
		expect(t, status.Configured["apns"], "missing staff push provider")
		must(t, c.Do(ctx, "POST", "/v1/admin/support/duty", M{"mode": "on", "capacity": 2}, nil))
	}
	for _, r := range []struct{ kind, channel string }{{"desk.new", "inbox"}, {"desk.message", "push"}} {
		must(t, f.admin.Do(ctx, "POST", "/v1/admin/notifications/rule", M{"kind": r.kind, "rule": M{"channels": []string{r.channel}, "enabled": true, "mode": "parallel"}}, nil))
	}
	guest := f.guestClient(t)
	var th api.Thread
	must(t, guest.Do(ctx, "POST", "/v1/support/open", nil, &th))
	send := func(k string) {
		must(t, guest.Do(ctx, "POST", "/v1/support/send", api.ChatPost{Thread: th.ID, Key: k, Text: "private chat content"}, nil))
	}
	now := time.Now().Unix() + 1
	send("start")
	must(t, first.Do(ctx, "POST", "/v1/admin/support/"+th.ID+"/claim", nil, nil))
	must(t, first.Do(ctx, "POST", "/v1/admin/support/duty", M{"mode": "busy", "revision": 1, "capacity": 2}, nil))
	send("followup")
	noticeDrain(t, f, now)
	expect(t, len(mock.payloads) == 1 && strings.Contains(mock.payloads[0], "notification") && !strings.Contains(mock.payloads[0], "private chat") && !strings.Contains(mock.payloads[0], th.ID), "staff notification must be generic and assigned once")
	var badge struct{ Aps struct{ Badge int } }
	var summary struct {
		Unread int
		Items  []struct{ Kind string }
	}
	must(t, json.Unmarshal([]byte(mock.payloads[0]), &badge))
	must(t, first.Do(ctx, "GET", "/v1/admin/inbox", nil, &summary))
	expect(t, summary.Unread == 1 && len(summary.Items) == 1 && summary.Items[0].Kind == "desk.assignment", "expected only the assignment in staff inbox: %+v", summary)
	mine := fetchDeskQueue(t, first, "mine", "", 0).Counts["mine_unread"]
	if mine < 1 || badge.Aps.Badge != summary.Unread+mine {
		t.Fatalf("staff launcher badge got %d, inbox %d assigned %d", badge.Aps.Badge, summary.Unread, mine)
	}

	noticeCount(t, f, "SELECT count(*) FROM push_jobs", 0)
	var id int64
	must(t, f.db.QueryRow(ctx, `SELECT m.id FROM notification_messages m JOIN notification_events e ON e.id=m.event_id WHERE m.recipient=$1 AND e.kind='desk.message' AND m.visible`, actor.ID).Scan(&id))
	check := func(c client.Client, n int) {
		t.Helper()
		var feed struct {
			Items []struct {
				ID       int64
				Resource string
			}
		}
		must(t, c.Do(ctx, "POST", "/v1/admin/inbox/list", M{"message": id}, &feed))
		expect(t, len(feed.Items) == n && (n == 0 || (feed.Items[0].ID == id && feed.Items[0].Resource == th.ID)), "message scope")
	}
	check(first, 1)
	check(second, 0)
	send("delayed")
	expandNotices(t, f, now+1)
	must(t, first.Do(ctx, "POST", "/v1/admin/support/"+th.ID+"/release", nil, nil))
	check(first, 0)
	must(t, second.Do(ctx, "POST", "/v1/admin/support/"+th.ID+"/claim", nil, nil))
	noticeDrain(t, f, now+4)
	expect(t, len(mock.payloads) == 1, "handoff must not replay a queued reply")
	noticeCount(t, f, "SELECT count(*) FROM notification_deliveries WHERE channel='push' AND code='CONVERSATION_CHANGED'", 1)
}

func TestNoticeDeskFollowOnce(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	a, staff := f.staffAccount(t, "followseat", "support")
	must(t, a.Do(ctx, "POST", "/v1/admin/support/duty", map[string]any{"mode": "on", "start": 540, "end": 1080, "capacity": 1, "autoAssign": false, "revision": 0}, nil))
	guest := f.guestClient(t)
	var th api.Thread
	must(t, guest.Do(ctx, "POST", "/v1/support/open", nil, &th))
	must(t, guest.Do(ctx, "POST", "/v1/support/send", api.ChatPost{Thread: th.ID, Key: "one", Text: "hello"}, nil))
	must(t, a.Do(ctx, "POST", "/v1/admin/support/"+th.ID+"/claim", nil, nil))
	now := time.Now().Unix() + 1
	noticeExec(t, f, "UPDATE support_threads SET desk_progress='follow',desk_due=$2 WHERE id=$1", th.ID, now)
	for _, d := range []int64{-1, 0, 1} {
		must(t, f.svc.ScanDeskNotices(ctx, now+d))
		noticeDrain(t, f, now+d)
		n := 1
		if d < 0 {
			n = 0
		}
		noticeCount(t, f, "SELECT count(*) FROM notification_messages m JOIN notification_events e ON e.id=m.event_id WHERE e.kind='desk.follow' AND m.recipient=$1", n, staff.ID)
	}
}

func TestNoticeDeskBusy(t *testing.T) {
	f := newFixture(t, time.Minute)
	a, s := f.staffAccount(t, "busy-seat", "support")
	for i, mode := range []string{"on", "busy", "off", "on"} {
		must(t, a.Do(t.Context(), "POST", "/v1/admin/support/duty", map[string]any{"mode": mode, "capacity": 3, "autoAssign": true, "revision": i}, nil))
		var active, available, receiving, servicing bool
		must(t, f.db.QueryRow(t.Context(), "SELECT notification_on_duty($1,$2),notification_available($1,$2),notification_desk_receiving($1,$2),notification_servicing($1,$2)", s.ID, time.Now().Unix()).Scan(&active, &available, &receiving, &servicing))
		expect(t, active == (mode == "on") && available == active && receiving == (mode != "off") && servicing == receiving, "wrong availability for %s", mode)
	}
}

func TestDeskPresenceRoles(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	desk, actor := f.staffAccount(t, "dualrole", "manager")
	member := f.device(t)
	_, err := member.Login(ctx, "dualrole@example.invalid", "Dedicated-test-only-dualrole", "member")
	must(t, err)
	var th api.Thread
	must(t, member.Do(ctx, "POST", "/v1/support/open", nil, &th))
	send := func(key string) int64 {
		var msg api.ChatMessage
		must(t, member.Do(ctx, "POST", "/v1/support/send", api.ChatPost{Thread: th.ID, Key: key, Text: "转人工"}, &msg))
		return msg.Seq
	}
	send("open")
	must(t, desk.Do(ctx, "POST", "/v1/admin/support/"+th.ID+"/claim", nil, nil))
	must(t, f.admin.Do(ctx, "POST", pushBase+"staff_apns/save", pushInput(0, appleKey(t)), nil))
	must(t, desk.Do(ctx, "POST", "/v1/admin/support/push/register", api.PushRegistration{DeviceID: "staff_installation_abc", Provider: "apns", Token: strings.Repeat("ab", 32), Enabled: true, Environment: "sandbox"}, nil))
	view := map[string]any{"thread": th.ID, "visible": true}
	must(t, member.Do(ctx, "POST", "/v1/support/presence", view, nil))
	check := func(guest, staff, legacy bool) {
		t.Helper()
		var a, b, c bool
		must(t, f.db.QueryRow(ctx, "SELECT notification_viewing($1,$2,$3,false),notification_viewing($1,$2,$3,true),notification_viewing($1,$2,$3)", actor.ID, th.ID, time.Now().Unix()).Scan(&a, &b, &c))
		expect(t, a == guest && b == staff && c == legacy, "member=%v desk=%v compatibility=%v", a, b, c)
	}
	first := send("from-member")
	check(true, false, false)
	noticeCount(t, f, "SELECT count(*) FROM push_jobs WHERE seq=$1", 1, first)
	must(t, desk.Do(ctx, "POST", "/v1/admin/support/presence", view, nil))
	check(true, true, true)
	second := send("while-reading")
	noticeCount(t, f, "SELECT count(*) FROM push_jobs WHERE seq=$1", 0, second)
	view["visible"] = false
	must(t, member.Do(ctx, "POST", "/v1/support/presence", view, nil))
	check(false, true, true)
	must(t, desk.Do(ctx, "POST", "/v1/admin/support/send", api.ChatPost{Thread: th.ID, Key: "reply-as-staff", Text: "reply"}, nil))
	check(false, true, false)
}
