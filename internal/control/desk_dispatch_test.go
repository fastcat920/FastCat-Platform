package control_test

import (
	"errors"
	"testing"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/client"
)

func TestDeskDispatchTransfer(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	type M = map[string]any
	from, a := f.staffAccount(t, "dispatchfrom", "support")
	to, b := f.staffAccount(t, "dispatchto", "support")
	third, c := f.staffAccount(t, "dispatchthird", "support")
	const desk = "/v1/admin/support/"
	must(t, from.Do(ctx, "POST", desk+"duty", M{"mode": "on", "capacity": 3}, nil))
	must(t, to.Do(ctx, "POST", desk+"duty", M{"mode": "on", "capacity": 1}, nil))
	var targets []struct {
		ID               string
		Active, Capacity int
	}
	must(t, from.Do(ctx, "GET", desk+"targets", nil, &targets))
	expect(t, len(targets) == 2, "targets include off-duty seats or exclude manual seats")
	ids := []string{}
	for range 2 {
		g := f.guestClient(t)
		var th api.Thread
		must(t, g.Do(ctx, "POST", "/v1/support/open", nil, &th))
		must(t, g.Do(ctx, "POST", "/v1/support/send", api.ChatPost{Thread: th.ID, Key: "start", Text: "help"}, nil))
		must(t, from.Do(ctx, "POST", desk+th.ID+"/claim", nil, nil))
		noticeExec(t, f, `INSERT INTO support_permissions(thread_id,staff_id,scope,expires,session_digest)
 VALUES($1,$2,'diagnose',$3,'test')`, th.ID, a.ID, time.Now().Unix()+500)
		ids = append(ids, th.ID)
	}
	transfer := func(c client.Client, id, owner, target string) error {
		return c.Do(ctx, "POST", desk+id+"/transfer", M{"owner": owner, "target": target}, nil)
	}
	expect(t, errors.Is(transfer(third, ids[0], a.ID, b.ID), api.Error{Code: "forbidden"}), "unrelated seat stole a thread")
	expect(t, errors.Is(transfer(from, ids[0], a.ID, c.ID), api.Error{Code: "conflict"}), "transferred to off-duty agent")
	// Race two chats into the same final slot.
	results := make(chan error, 2)
	for _, id := range ids {
		go func() { results <- transfer(from, id, a.ID, b.ID) }()
	}
	var successes int
	for range 2 {
		e := <-results
		if e == nil {
			successes++
		} else if !errors.Is(e, api.Error{Code: "conflict"}) {
			t.Fatal(e)
		}
	}
	expect(t, successes == 1, "transfer did not serialize target capacity")
	var moved string
	must(t, f.db.QueryRow(ctx, "SELECT id FROM support_threads WHERE assigned=$1", b.ID).Scan(&moved))
	noticeCount(t, f, "SELECT count(*) FROM support_permissions WHERE thread_id=$1", 0, moved)
	noticeCount(t, f, "SELECT count(*) FROM support_permissions WHERE staff_id=$1", 1, a.ID)
	noticeCount(t, f, `SELECT count(*) FROM audit_events WHERE target=$1 AND reason='转交会话' AND outcome='ok' AND changes->0->>'after'=$2`, 1, moved, b.ID)
	expect(t, errors.Is(transfer(from, moved, a.ID, b.ID), api.Error{Code: "conflict"}), "stale owner accepted")
	noticeExec(t, f, "INSERT INTO notification_duty(staff_id,supervisor) VALUES($1,true)", c.ID)
	must(t, transfer(third, moved, b.ID, a.ID))
	noticeExec(t, f, "UPDATE notification_duty SET capabilities='{}' WHERE staff_id=$1", c.ID)
	expect(t, errors.Is(transfer(third, moved, a.ID, b.ID), api.Error{Code: "forbidden"}), "supervisor ignored capabilities")
	expect(t, errors.Is(third.Do(ctx, "GET", desk+"targets", nil, nil), api.Error{Code: "forbidden"}), "forbidden transfer targets leaked")
}

func TestDeskDispatchQueueAndTimeout(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	type M = map[string]any
	from, a := f.staffAccount(t, "queuefirst", "support")
	to, b := f.staffAccount(t, "queuesecond", "support")
	const duty = "/v1/admin/support/duty"
	must(t, from.Do(ctx, "POST", duty, M{"mode": "on", "capacity": 1, "autoAssign": true}, nil))
	noticeExec(t, f, `UPDATE desk_policy SET config=config||'{"autoAssign":false,"offlineSeconds":5,"firstResponseSeconds":10,"escalationSeconds":30}'::jsonb`)
	var status struct {
		Available bool
		Dispatch  bool `json:"dispatch_enabled"`
	}
	must(t, from.Do(ctx, "GET", duty, nil, &status))
	expect(t, !status.Available && !status.Dispatch, "global dispatch pause ignored by duty status")
	g := f.guestClient(t)
	var th api.Thread
	must(t, g.Do(ctx, "POST", "/v1/support/open", nil, &th))
	send := func(key string) {
		t.Helper()
		must(t, g.Do(ctx, "POST", "/v1/support/send", api.ChatPost{Thread: th.ID, Key: key, Text: "help"}, nil))
	}
	send("start")
	base := time.Now().Unix()
	check := func(ts int64, want string) {
		t.Helper()
		must(t, f.svc.ScanDeskNotices(ctx, ts))
		var got string
		must(t, f.db.QueryRow(ctx, "SELECT coalesce(assigned,'') FROM support_threads WHERE id=$1", th.ID).Scan(&got))
		if got != want {
			t.Fatalf("at +%d owner=%q want=%q", ts-base, got, want)
		}
	}
	check(base, "")
	noticeExec(t, f, `UPDATE desk_policy SET config=config||'{"autoAssign":true}'::jsonb`)
	must(t, from.Do(ctx, "GET", duty, nil, &status))
	expect(t, status.Available && status.Dispatch, "dispatcher remained paused")
	newGuest := f.guestClient(t)
	var newer api.Thread
	must(t, newGuest.Do(ctx, "POST", "/v1/support/open", nil, &newer))
	must(t, newGuest.Do(ctx, "POST", "/v1/support/send", api.ChatPost{Thread: newer.ID, Key: "new", Text: "help"}, nil))
	noticeCount(t, f, "SELECT count(*) FROM support_threads WHERE assigned IS NOT NULL", 0)
	noticeExec(t, f, "UPDATE support_threads SET guest_until=0 WHERE id=$1", newer.ID)
	noticeExec(t, f, "UPDATE support_threads SET ai_active=true WHERE id=$1", th.ID)
	check(base, "")
	noticeExec(t, f, "UPDATE support_threads SET ai_active=false WHERE id=$1", th.ID)
	check(base, a.ID)
	must(t, from.Do(ctx, "POST", "/v1/admin/support/"+th.ID+"/release", nil, nil))
	send("followup")
	check(base+1, "")
	must(t, to.Do(ctx, "POST", duty, M{"mode": "on", "capacity": 1, "autoAssign": true}, nil))
	check(base+1, b.ID)
	noticeExec(t, f, "UPDATE support_threads SET moved_at=$2 WHERE id=$1", th.ID, base)
	noticeExec(t, f, "UPDATE notification_waiting SET waiting_since=$2 WHERE thread_id=$1", th.ID, base)
	check(base+9, b.ID)
	check(base+10, a.ID)
	noticeCount(t, f, `SELECT count(*) FROM audit_events WHERE action='desk.dispatch' AND reason='超时转派' AND target=$1`, 1, th.ID)
	must(t, from.Do(ctx, "POST", duty, M{"mode": "off", "capacity": 1, "autoAssign": true, "revision": 1}, nil))
	noticeExec(t, f, "UPDATE support_threads SET moved_at=$2 WHERE id=$1", th.ID, base+10)
	check(base+15, a.ID) // No immediate bounce to the previous agent.
	check(base+30, a.ID)
	check(base+31, a.ID)
	noticeCount(t, f, `SELECT count(*) FROM notification_events WHERE kind='desk.escalation' AND fields->>'resource'=$1`, 1, th.ID)
	check(base+70, b.ID)
	noticeCount(t, f, `SELECT count(*) FROM audit_events WHERE action='desk.dispatch' AND reason='离线转派' AND target=$1`, 1, th.ID)
}
