package control_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/client"
)

const deskQueuePath = "/v1/admin/support/queue"

type testDeskQueue struct {
	Items  []api.Thread
	Total  int
	Counts map[string]int
}

func fetchDeskQueue(t *testing.T, c client.Client, view, q string, offset int) testDeskQueue {
	t.Helper()
	var page testDeskQueue
	must(t, c.Do(t.Context(), "POST", deskQueuePath, map[string]any{"view": view, "q": q, "limit": 1, "offset": offset}, &page))
	expect(t, page.Total == page.Counts[view], "queue total and facet diverged")
	return page
}

func TestDeskQueueScopeAndCounts(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	a, first := f.staffAccount(t, "queueviewer", "support")
	b, second := f.staffAccount(t, "queueowner", "support")
	member := f.device(t)
	_, err := member.Login(ctx, mail, pass, "desk")
	must(t, err)
	open := func(c client.Client) string {
		t.Helper()
		var thread api.Thread
		must(t, c.Do(ctx, "POST", "/v1/support/open", nil, &thread))
		must(t, c.Do(ctx, "POST", "/v1/support/send", api.ChatPost{Thread: thread.ID, Key: "start", Text: "hello"}, nil))
		return thread.ID
	}
	id := open(member)
	old := open(f.guestClient(t))
	ai := open(f.guestClient(t))
	noticeExec(t, f, "UPDATE support_threads SET ai_active=true WHERE id=$1", ai)
	noticeExec(t, f, "UPDATE notification_waiting SET waiting_since=$2 WHERE thread_id=$1", old, time.Now().Unix()-30)
	noticeExec(t, f, `UPDATE desk_policy SET config=config||'{"firstResponseSeconds":20}'::jsonb`)
	var number string
	must(t, f.db.QueryRow(ctx, "SELECT member_no::text FROM accounts WHERE email=$1", mail).Scan(&number))
	noticeExec(t, f, "UPDATE accounts SET avatar=decode('abcd','hex') WHERE email=$1", mail)
	for _, query := range []string{number, "#" + number, mail} {
		expect(t, fetchDeskQueue(t, a, "open", query, 0).Total == 0, "unclaimed customer identity enumerated")
	}
	var workbench struct {
		Support []struct{ Waiting, Active, Unread int }
	}
	must(t, a.Do(ctx, "POST", "/v1/admin/workbench", map[string]int64{"from": 1, "until": 3600}, &workbench))
	expect(t, len(workbench.Support) == 1 && workbench.Support[0].Waiting == 2 && workbench.Support[0].Active == 0 && workbench.Support[0].Unread == 0, "unassigned messages affected my inbox: %+v", workbench)
	page := fetchDeskQueue(t, a, "open", "", 0)
	expect(t, page.Total == 3 && len(page.Items) == 1 && page.Items[0].ID == old, "wrong queue order")
	expect(t, page.Counts["ai"] == 1 && page.Counts["waiting"] == 2 && page.Counts["guest"] == 2 && page.Counts["member"] == 1 && page.Counts["unread"] == 3 && page.Counts["overdue"] == 1, "inconsistent counts %+v", page.Counts)
	var snapshot, delta struct {
		Items    []api.Thread
		Versions map[string]string
		Order    []string
	}
	must(t, a.Do(ctx, "POST", deskQueuePath, map[string]any{"scope": "waiting", "known": map[string]string{}}, &snapshot))
	must(t, a.Do(ctx, "POST", deskQueuePath, map[string]any{"scope": "waiting", "known": snapshot.Versions}, &delta))
	expect(t, len(snapshot.Items) == 2 && len(delta.Items) == 0 && len(delta.Order) == 2 && delta.Order[0] == old, "queue delta mismatch")
	snapshot.Versions[old] = "stale"
	var changed testDeskQueue
	must(t, a.Do(ctx, "POST", deskQueuePath, map[string]any{"scope": "waiting", "known": snapshot.Versions}, &changed))
	expect(t, len(changed.Items) == 1 && changed.Items[0].ID == old, "expected only the stale thread")
	var combo testDeskQueue
	must(t, a.Do(ctx, "POST", deskQueuePath, map[string]any{"scope": "waiting", "filters": []string{"overdue", "guest", "awaiting"}}, &combo))
	expect(t, combo.Total == 1 && combo.Items[0].ID == old && combo.Items[0].Preview == "hello" && combo.Items[0].Overdue, "combined queue %+v", combo)
	expect(t, a.Do(ctx, "POST", deskQueuePath, map[string]any{"scope": "all"}, nil) != nil, "all scope leaked")
	_, ok := page.Counts["all"]
	expect(t, !ok, "non-supervisor received global count")
	page = fetchDeskQueue(t, a, "open", "", 1)
	expect(t, page.Total == 3 && len(page.Items) == 1 && page.Items[0].ID == id, "offset skipped a waiting chat")
	expect(t, fetchDeskQueue(t, a, "ai", ai[:6], 0).Total == 1, "displayed identifier not searchable")
	expect(t, errors.Is(a.Do(ctx, "POST", deskQueuePath, map[string]any{"view": "all"}, nil), api.Error{Code: "forbidden"}), "non-supervisor could browse all")
	for _, bad := range []map[string]any{{"limit": 101}, {"offset": -1}, {"view": "unknown"}} {
		expect(t, a.Do(ctx, "POST", deskQueuePath, bad, nil) != nil, "invalid filter accepted")
	}
	path := "/v1/admin/support/" + id + "/"
	must(t, b.Do(ctx, "POST", path+"claim", nil, nil))
	for _, query := range []string{number, "#" + number, strings.ToUpper(mail), id} {
		p := fetchDeskQueue(t, b, "mine", query, 0)
		expect(t, p.Total == 1 && p.Items[0].ID == id && p.Counts["guest"] == 0 && p.Items[0].Label == mail && len(p.Items[0].Avatar) == 2, "exact member search failed")
		expect(t, fetchDeskQueue(t, a, "open", query, 0).Total == 0, "unrelated seat saw an assigned member")
	}
	expect(t, fetchDeskQueue(t, b, "mine", "device-test@", 0).Total == 0, "fuzzy email leaked a member")
	noticeExec(t, f, "UPDATE notification_duty SET capabilities='{}' WHERE staff_id=$1", second.ID)
	hidden := fetchDeskQueue(t, b, "mine", id, 0)
	expect(t, hidden.Total == 1 && hidden.Items[0].Label != mail && len(hidden.Items[0].Avatar) == 0, "profile leaked")
	expect(t, fetchDeskQueue(t, b, "mine", mail, 0).Total == 0, "seat without profile privilege searched email")
	noticeExec(t, f, "INSERT INTO notification_duty(staff_id,supervisor) VALUES($1,true)", first.ID)
	expect(t, fetchDeskQueue(t, a, "all", mail, 0).Total == 1, "supervisor cannot find assigned customer")
	must(t, b.Do(ctx, "POST", path+"close", nil, nil))
	noticeExec(t, f, "UPDATE support_threads SET last_seat=$2 WHERE id=$1", id, first.ID)
	page = fetchDeskQueue(t, b, "closed", "", 0)
	expect(t, page.Total == 1 && !page.Items[0].Assigned && page.Items[0].OwnerID == second.ID, "lost archived round ownership")
	noticeExec(t, f, "UPDATE notification_duty SET supervisor=false WHERE staff_id=$1", first.ID)
	expect(t, fetchDeskQueue(t, a, "closed", "", 0).Total == 0, "stale last_seat overrode round owner")
}

func TestDeskQueuePreviewScope(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	a, first := f.staffAccount(t, "previewagent", "support")
	b, other := f.staffAccount(t, "previewother", "support")
	g := f.guestClient(t)
	var th api.Thread
	must(t, g.Do(ctx, "POST", "/v1/support/open", nil, &th))
	path := "/v1/admin/support/" + th.ID + "/"
	send := func(key, text string) {
		t.Helper()
		must(t, g.Do(ctx, "POST", "/v1/support/send", api.ChatPost{Thread: th.ID, Key: key, Text: text}, nil))
	}
	for n := range 9 {
		key := fmt.Sprintf("msg%d", n)
		send(key, key)
	}
	send("private", "验证码 123456")
	noticeExec(t, f, "UPDATE support_messages SET file_id='sample-file' WHERE thread_id=$1 AND op_key='msg8'", th.ID)
	preview := func(c client.Client) api.ChatPage {
		t.Helper()
		var page api.ChatPage
		must(t, c.Do(ctx, "POST", path+"preview", struct{}{}, &page))
		return page
	}
	denied := func(c client.Client) {
		t.Helper()
		expect(t, errors.Is(c.Do(ctx, "POST", path+"preview", struct{}{}, nil), api.Error{Code: "forbidden"}), "preview exposed another agent's chat")
	}
	page := preview(a)
	expect(t, len(page.Messages) == 8 && page.More && page.Messages[0].Text == "msg2" && page.Messages[6].File == "" && !strings.Contains(page.Messages[7].Text, "123456"), "preview order, size, or redaction")
	noticeCount(t, f, "SELECT count(*) FROM support_threads WHERE id=$1 AND assigned IS NULL AND staff_seen=0", 1, th.ID)
	noticeCount(t, f, "SELECT count(*) FROM notification_presence WHERE thread_id=$1", 0, th.ID)
	must(t, a.Do(ctx, "POST", path+"claim", nil, nil))
	noticeExec(t, f, "INSERT INTO support_permissions(thread_id,staff_id,scope,expires,session_digest,request_id) VALUES($1,$2,'refresh',$3,'guest','private')", th.ID, first.ID, time.Now().Unix()+60)
	page = preview(a)
	expect(t, page.Thread.RefreshUntil == 0 && page.Thread.RefreshID == "" && page.Messages[6].File == "", "preview leaked consent or file")
	denied(b)
	noticeExec(t, f, "INSERT INTO notification_duty(staff_id,supervisor) VALUES($1,true)", other.ID)
	page = preview(b)
	expect(t, page.Thread.OwnerID == first.ID && !strings.Contains(page.Messages[7].Text, "123456"), "supervisor preview did not mask content")
	noticeExec(t, f, "UPDATE notification_duty SET supervisor=false WHERE staff_id=$1", other.ID)
	must(t, a.Do(ctx, "POST", path+"close", nil, nil))
	denied(b)
	expect(t, preview(a).Thread.Closed, "closed conversation no longer accessible by its owner")
	send("newround", "next")
	page = preview(b)
	expect(t, len(page.Messages) == 1 && page.Messages[0].Text == "next" && !page.More && page.Thread.Round == 2, "preview leaked a prior round")
}

func TestDeskFollow(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	a, _ := f.staffAccount(t, "seat1", "support")
	b, _ := f.staffAccount(t, "seat2", "support")
	g := f.guestClient(t)
	var thread api.Thread
	must(t, g.Do(ctx, "POST", "/v1/support/open", nil, &thread))
	send := func(key string) {
		must(t, g.Do(ctx, "POST", "/v1/support/send", api.ChatPost{Thread: thread.ID, Key: key, Text: "hello"}, nil))
	}
	send("first")
	path := "/v1/admin/support/" + thread.ID + "/"
	must(t, a.Do(ctx, "POST", path+"claim", nil, nil))
	r := fetchDeskQueue(t, a, "mine", "", 0).Items[0]
	in := map[string]any{"priority": 3, "subject": "billing", "note": "private note", "progress": "follow", "due": time.Now().Unix() + 600, "round": r.Round, "revision": r.DeskRevision}
	expect(t, b.Do(ctx, "POST", path+"case", in, nil) != nil, "non-owner edited case")
	must(t, a.Do(ctx, "POST", path+"case", in, nil))
	expect(t, a.Do(ctx, "POST", path+"case", in, nil) != nil, "stale edit")
	expect(t, fetchDeskQueue(t, a, "follow", "", 0).Total == 1, "no follow")
	must(t, g.Do(ctx, "GET", "/v1/support/status", nil, &thread))
	expect(t, fetchDeskQueue(t, a, "mine", "", 0).Items[0].Note == "private note", "note missing")
	expect(t, thread.Note == "" && thread.Subject == "" && thread.Due == 0, "private case exposed")
	send("next")
	expect(t, fetchDeskQueue(t, a, "follow", "", 0).Total == 0, "customer reply did not reopen")
}

func TestDeskUnseenVersusAwaiting(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	seat, _ := f.staffAccount(t, "replycheck", "support")
	guest := f.guestClient(t)
	var th api.Thread
	must(t, guest.Do(ctx, "POST", "/v1/support/open", nil, &th))
	send := func(key string) api.ChatMessage {
		var m api.ChatMessage
		must(t, guest.Do(ctx, "POST", "/v1/support/send", api.ChatPost{Thread: th.ID, Key: key, Text: "网络问题"}, &m))
		return m
	}
	m := send("one")
	must(t, seat.Do(ctx, "POST", "/v1/admin/support/"+th.ID+"/claim", nil, nil))
	check := func(key string, want int) {
		t.Helper()
		var page testDeskQueue
		must(t, seat.Do(ctx, "POST", deskQueuePath, map[string]any{"scope": "mine", "q": "网络", "filters": []string{key}}, &page))
		expect(t, page.Total == want, "wrong %s count %d", key, page.Total)
	}
	check("unread", 1)
	must(t, seat.Do(ctx, "POST", "/v1/admin/support/read", api.ChatRead{Thread: th.ID, Seq: m.Seq}, nil))
	check("unread", 0)
	check("awaiting", 1)
	must(t, seat.Do(ctx, "POST", "/v1/admin/support/send", api.ChatPost{Thread: th.ID, Key: "respond", Text: "请重试"}, nil))
	check("awaiting", 0)
	check("replied", 1)
	send("again")
	check("awaiting", 1)
	check("unread", 1)
}
