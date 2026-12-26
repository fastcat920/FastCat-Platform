package control_test

import (
	"errors"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/client"
)

func deskRace(t *testing.T, first, second func() error) int {
	t.Helper()
	start := make(chan struct{})
	var results [2]error
	var wg sync.WaitGroup
	for i, run := range []func() error{first, second} {
		wg.Go(func() { <-start; results[i] = run() })
	}
	close(start)
	wg.Wait()
	for i, err := range results {
		if err == nil && errors.Is(results[1-i], api.Error{Code: "conflict"}) {
			return i
		}
	}
	t.Fatalf("expected one success and one conflict: %v", results)
	return -1
}

func safetyThread(t *testing.T, user client.Client) string {
	t.Helper()
	ctx := t.Context()
	var th api.Thread
	must(t, user.Do(ctx, "POST", "/v1/support/open", nil, &th))
	must(t, user.Do(ctx, "POST", "/v1/support/send", api.ChatPost{Thread: th.ID, Key: "start", Text: "如何切换节点"}, nil))
	return th.ID
}

func TestDeskClaimAndTransferShareCapacity(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	const base = "/v1/admin/support/"
	owner, a := f.staffAccount(t, "owner-safety", "support")
	target, b := f.staffAccount(t, "single-slot", "support")
	other, c := f.staffAccount(t, "alt-slot", "support")
	for _, seat := range []client.Client{target, other} {
		must(t, seat.Do(ctx, "POST", base+"duty", map[string]any{"mode": "on", "capacity": 1}, nil))
	}
	moving := safetyThread(t, f.guestClient(t))
	waiting := safetyThread(t, f.guestClient(t))
	must(t, owner.Do(ctx, "POST", base+moving+"/claim", nil, nil))
	transfer := func(id string) error {
		return owner.Do(ctx, "POST", base+moving+"/transfer", map[string]string{"owner": a.ID, "target": id}, nil)
	}
	// A manual claim and a transfer must see the same last free slot.
	winner := deskRace(t, func() error { return transfer(b.ID) }, func() error {
		return target.Do(ctx, "POST", base+waiting+"/claim", nil, nil)
	})
	selected := []string{moving, waiting}[winner]
	noticeCount(t, f, "SELECT count(*) FROM support_threads WHERE assigned=$1", 1, b.ID)
	noticeCount(t, f, "SELECT count(*) FROM support_threads WHERE id=$1 AND assigned=$2", 1, selected, b.ID)
	must(t, target.Do(ctx, "POST", base+selected+"/release", nil, nil))
	if winner == 0 {
		must(t, owner.Do(ctx, "POST", base+moving+"/claim", nil, nil))
	}
	// Two supervisors/tabs can race different destinations for one chat.
	winner = deskRace(t, func() error { return transfer(b.ID) }, func() error { return transfer(c.ID) })
	noticeCount(t, f, "SELECT count(*) FROM support_threads WHERE id=$1 AND assigned=$2", 1, moving, []string{b.ID, c.ID}[winner])
	expect(t, owner.Do(ctx, "POST", base+"send", api.ChatPost{Thread: moving, Key: "stale", Text: "过期草稿", Round: 1}, nil) != nil, "stale owner could send")
	must(t, []client.Client{target, other}[winner].Do(ctx, "POST", base+"send", api.ChatPost{Thread: moving, Key: "current", Text: "已接待", Round: 1}, nil))
	noticeCount(t, f, "SELECT count(*) FROM support_messages WHERE thread_id=$1 AND from_staff", 1, moving)
}

func TestDeskRevocationPermanentlyCancelsCommands(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	seat, a := f.staffAccount(t, "revocation-safe", "support")
	member := f.device(t)
	_, e := member.Login(ctx, mail, pass, "primary")
	must(t, e)
	thread := safetyThread(t, member)
	base := "/v1/admin/support/" + thread + "/"
	must(t, seat.Do(ctx, "POST", base+"claim", nil, nil))
	grant := func(c client.Client, scope string) {
		t.Helper()
		must(t, c.Do(ctx, "POST", "/v1/support/consent", api.Consent{Thread: thread, Owner: a.ID, Scope: scope, Seconds: 300}, nil))
	}
	status := func() api.Thread {
		t.Helper()
		var th api.Thread
		must(t, member.Do(ctx, "GET", "/v1/support/status", nil, &th))
		return th
	}
	grant(member, "diagnose")
	grant(member, "refresh")
	must(t, seat.Do(ctx, "POST", base+"refresh", nil, nil))
	old := status()
	expect(t, old.RefreshID != "" && old.DiagnoseUntil > 0, "missing grants")
	for revision, caps := range [][]string{{}, {"diagnose"}} {
		settings := map[string]any{"id": a.ID, "name": "值班员", "mode": "on", "enabled": true,
			"capacity": 5, "revision": revision, "capabilities": caps}
		must(t, f.admin.Do(ctx, "POST", "/v1/admin/seats/settings", settings, nil))
		th := status()
		expect(t, th.RefreshID == "" && th.DiagnoseUntil == 0 && th.RefreshUntil == 0, "stale consent after revision %d", revision)
	}
	expect(t, seat.Do(ctx, "POST", base+"diagnose", nil, nil) != nil, "revoked permission resurrected")
	expect(t, member.Do(ctx, "POST", "/v1/support/refreshed", api.Code{Code: old.RefreshID}, nil) != nil, "revoked command acknowledged")
	grant(member, "refresh")
	must(t, seat.Do(ctx, "POST", base+"refresh", nil, nil))
	next := status()
	expect(t, next.RefreshID != "" && next.RefreshID != old.RefreshID, "refresh ID reused after revocation")
	expect(t, member.Do(ctx, "POST", "/v1/support/refreshed", api.Code{Code: old.RefreshID}, nil) != nil, "stale ack consumed new grant")
	must(t, member.Do(ctx, "POST", "/v1/support/refreshed", api.Code{Code: next.RefreshID}, nil))
}

func TestDeskLogoutAllowsFreshDeviceConsent(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	seat, a := f.staffAccount(t, "logout-safe", "support")
	member, web := f.device(t), f.device(t)
	_, e := member.Login(ctx, mail, pass, "primary")
	must(t, e)
	pub, e := web.Key.PublicKey()
	must(t, e)
	var auth api.Session
	must(t, web.Do(ctx, "POST", "/v1/auth/web", api.Login{Email: mail, Password: pass, Public: pub, Name: "browser"}, &auth))
	web.Token = auth.Token
	thread := safetyThread(t, member)
	base := "/v1/admin/support/" + thread + "/"
	must(t, seat.Do(ctx, "POST", base+"claim", nil, nil))
	grant := func(c client.Client, scope string) {
		t.Helper()
		must(t, c.Do(ctx, "POST", "/v1/support/consent", api.Consent{Thread: thread, Owner: a.ID, Scope: scope, Seconds: 300}, nil))
	}
	grant(web, "diagnose")
	grant(member, "refresh")
	must(t, web.Do(ctx, "POST", "/v1/auth/logout", nil, nil))
	var status api.Thread
	must(t, member.Do(ctx, "GET", "/v1/support/status", nil, &status))
	expect(t, status.DiagnoseUntil == 0 && status.RefreshUntil > 0, "logout failed to isolate web and device grants")
	grant(member, "diagnose")
	must(t, seat.Do(ctx, "POST", base+"diagnose", nil, nil))
	must(t, seat.Do(ctx, "POST", base+"refresh", nil, nil))
	must(t, member.Do(ctx, "POST", "/v1/auth/logout", nil, nil))
	_, e = member.Login(ctx, mail, pass, "primary")
	must(t, e)
	grant(member, "refresh")
	grant(member, "diagnose")
	_, e = member.Login(ctx, mail, pass, "primary")
	must(t, e)
	var renewed api.Thread
	must(t, member.Do(ctx, "GET", "/v1/support/status", nil, &renewed))
	expect(t, renewed.DiagnoseUntil == 0 && renewed.RefreshUntil == 0 && renewed.RefreshID == "", "replacement login retained obsolete consent")
	grant(member, "refresh")
}

func TestDeskTakeoverDoesNotRequeueAnsweredQuestion(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	enableWorkerModel(t, f)
	seat, _ := f.staffAccount(t, "answered-safe", "support")
	guest := f.guestClient(t)
	thread := safetyThread(t, guest)
	path := "/v1/admin/support/" + thread + "/"
	must(t, seat.Do(ctx, "POST", path+"claim", nil, nil))
	must(t, seat.Do(ctx, "POST", "/v1/admin/support/send", api.ChatPost{Thread: thread, Key: "reply", Text: "已处理", Round: 1}, nil))
	must(t, seat.Do(ctx, "POST", path+"handback", nil, nil))
	must(t, seat.Do(ctx, "POST", path+"claim", nil, nil))
	noticeCount(t, f, "SELECT count(*) FROM notification_waiting WHERE thread_id=$1", 0, thread)
	must(t, seat.Do(ctx, "POST", path+"handback", nil, nil))
	must(t, guest.Do(ctx, "POST", "/v1/support/send", api.ChatPost{Thread: thread, Key: "followup", Text: "如何切换节点"}, nil))
	must(t, seat.Do(ctx, "POST", path+"claim", nil, nil))
	noticeCount(t, f, "SELECT count(*) FROM notification_waiting WHERE thread_id=$1 AND first_seq=(SELECT seq FROM support_messages WHERE thread_id=$1 AND op_key='followup')", 1, thread)
}

func TestDeskStaleWorkerCannotDuplicateRecoveredAnswer(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	enableWorkerModel(t, f)
	thread := safetyThread(t, f.guestClient(t))
	var calls atomic.Int32
	f.svc.AssistantTransport = aiHTTP(func(r *http.Request) (*http.Response, error) {
		if calls.Add(1) == 1 {
			// Simulate a stalled worker whose lease expired while waiting for its provider.
			if _, err := f.db.Exec(ctx, "UPDATE desk_ai_jobs SET lease_until=1 WHERE thread_id=$1", thread); err != nil {
				return nil, err
			}
			if found, err := f.svc.ProcessDeskAI(ctx); err != nil || !found {
				return nil, errors.New("failed to recover lease")
			}
		}
		return workerReply()
	})
	found, e := f.svc.ProcessDeskAI(ctx)
	must(t, e)
	expect(t, found && calls.Load() == 2, "expected one stale worker and one recovery")
	noticeCount(t, f, "SELECT count(*) FROM support_messages WHERE thread_id=$1 AND actor='desk/ai' AND body=$2", 1, thread, deskWorkerAnswer)
	noticeCount(t, f, "SELECT count(*) FROM desk_ai_jobs WHERE thread_id=$1", 0, thread)
	noticeCount(t, f, "SELECT count(*) FROM notification_waiting WHERE thread_id=$1", 0, thread)
}

// Two tabs can display different rounds of the same thread owned by the
// same seat. A late request from the first tab must not affect round two.
func TestDeskRoundBoundMutations(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	enableWorkerModel(t, f)
	seat, a := f.staffAccount(t, "two-tabs", "support")
	other, b := f.staffAccount(t, "fresh-tab", "support")
	must(t, other.Do(ctx, "POST", "/v1/admin/support/duty", map[string]any{"mode": "on", "capacity": 2}, nil))
	guest := f.guestClient(t)
	th := safetyThread(t, guest)
	path := "/v1/admin/support/" + th + "/"
	action := func(op string, round int64) error {
		body := map[string]any{"round": round}
		if op == "transfer" {
			body["target"], body["owner"] = b.ID, a.ID
		}
		return seat.Do(ctx, "POST", path+op, body, nil)
	}
	stale := func(op string) {
		t.Helper()
		err := action(op, 1)
		expect(t, errors.Is(err, api.Error{Code: "conflict"}), "stale %s: %v", op, err)
	}
	must(t, action("claim", 1))
	must(t, action("close", 1))
	must(t, guest.Do(ctx, "POST", "/v1/support/send", api.ChatPost{Thread: th, Key: "reopen", Text: "如何切换节点"}, nil))
	stale("claim")
	noticeCount(t, f, "SELECT count(*) FROM support_threads WHERE id=$1 AND round_no=2 AND ai_active AND assigned IS NULL", 1, th)
	noticeCount(t, f, "SELECT count(*) FROM desk_ai_jobs WHERE thread_id=$1 AND round_no=2", 1, th)
	must(t, action("claim", 2))
	must(t, seat.Do(ctx, "POST", "/v1/admin/support/send", api.ChatPost{Thread: th, Key: "reply-new", Round: 2, Text: "再次处理"}, nil))
	for _, op := range []string{"release", "close", "transfer", "handback"} {
		stale(op)
	}
	err := f.admin.Do(ctx, "POST", "/v1/admin/seats/"+th+"/return", map[string]any{"owner": a.ID, "round": 1}, nil)
	expect(t, errors.Is(err, api.Error{Code: "conflict"}), "stale admin return: %v", err)
	noticeCount(t, f, "SELECT count(*) FROM support_threads WHERE id=$1 AND round_no=2 AND assigned=$2 AND NOT closed AND NOT ai_active", 1, th, a.ID)
	must(t, action("handback", 2))
	must(t, action("claim", 2))
	must(t, action("release", 2))
	must(t, action("claim", 2))
	must(t, action("transfer", 2))
	noticeCount(t, f, "SELECT count(*) FROM support_threads WHERE id=$1 AND round_no=2 AND assigned=$2", 1, th, b.ID)
}

func TestDeskHiddenThreadsAndSeatDisable(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	seat, a := f.staffAccount(t, "hidden-seat", "support")
	must(t, seat.Do(ctx, "POST", "/v1/admin/support/duty", map[string]any{"mode": "on", "capacity": 1}, nil))
	member := f.device(t)
	_, err := member.Login(ctx, mail, pass, "primary")
	must(t, err)
	op := func(id, action string) error {
		return seat.Do(ctx, "POST", "/v1/admin/support/"+id+"/"+action, nil, nil)
	}
	suspended := safetyThread(t, member)
	must(t, op(suspended, "claim"))
	noticeExec(t, f, "UPDATE accounts SET suspended=true WHERE email=$1", mail)
	expect(t, errors.Is(op(suspended, "claim"), api.Error{Code: "conflict"}), "stale preview allowed a disabled account")
	expired := safetyThread(t, f.guestClient(t))
	must(t, op(expired, "claim"))
	noticeExec(t, f, "UPDATE support_threads SET guest_until=1 WHERE id=$1", expired)
	expect(t, errors.Is(op(expired, "claim"), api.Error{Code: "conflict"}), "expired guest accepted")
	live := safetyThread(t, f.guestClient(t))
	must(t, op(live, "claim"))
	var overview struct {
		Seats []struct {
			ID    string
			Chats []struct{ ID string }
		}
	}
	must(t, f.admin.Do(ctx, "GET", "/v1/admin/seats", nil, &overview))
	var found bool
	for _, record := range overview.Seats {
		if record.ID == a.ID {
			found = len(record.Chats) == 1 && record.Chats[0].ID == live
		}
	}
	expect(t, found, "seat list includes invisible chats")
	disable := func() error {
		settings := map[string]any{"id": a.ID, "name": "休班", "mode": "off", "enabled": false, "capacity": 1, "revision": 1}
		return f.admin.Do(ctx, "POST", "/v1/admin/seats/settings", settings, nil)
	}
	expect(t, errors.Is(disable(), api.Error{Code: "seat_busy"}), "live chat did not block disabling seat")
	noticeCount(t, f, "SELECT count(*) FROM support_threads WHERE assigned=$1", 3, a.ID)
	must(t, op(live, "close"))
	must(t, disable())
	noticeCount(t, f, "SELECT count(*) FROM support_threads WHERE assigned=$1", 0, a.ID)
	noticeCount(t, f, "SELECT count(*) FROM support_rounds WHERE thread_id IN ($1,$2) AND seat=$3", 2, suspended, expired, a.ID)
	noticeCount(t, f, "SELECT count(*) FROM support_messages WHERE thread_id IN ($1,$2) AND NOT from_staff", 2, suspended, expired)
}
