package control_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"fastcat.local/platform/api"
)

func TestDeskContextAccessAndHistory(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t, time.Minute)
	seat, staff := f.staffAccount(t, "contextagent", "support")
	member := f.device(t)
	_, err := member.Login(ctx, mail, pass, "Mobile")
	must(t, err)
	var th api.Thread
	must(t, member.Do(ctx, "POST", "/v1/support/open", nil, &th))
	path := "/v1/admin/support/" + th.ID + "/"
	empty := struct{}{}
	send := func(key string) {
		t.Helper()
		must(t, member.Do(ctx, "POST", "/v1/support/send", api.ChatPost{Thread: th.ID, Key: key, Text: "如何切换节点"}, nil))
	}
	member.Platform, member.Version = "ios", "1.2.3"
	send("initial")
	var sentPage api.ChatPage
	must(t, member.Do(ctx, "POST", "/v1/support/messages", api.ChatCursor{Thread: th.ID}, &sentPage))
	expect(t, len(sentPage.OwnKeys) == 1, "author missing reconciliation key")
	expect(t, seat.Do(ctx, "POST", path+"context", empty, nil) != nil, "unassigned seat read personal data")
	must(t, seat.Do(ctx, "POST", path+"claim", nil, nil))
	noticeExec(t, f, "UPDATE staff SET pending_review=true WHERE id=$1", staff.ID)
	must(t, seat.Do(ctx, "POST", path+"context", empty, nil))
	manager, admin := f.staffAccount(t, "contextmanager", "manager")
	noticeExec(t, f, "UPDATE staff SET pending_review=true WHERE id=$1", admin.ID)
	must(t, manager.Do(ctx, "POST", path+"context", empty, nil))
	must(t, manager.Do(ctx, "POST", path+"history", empty, nil))
	noticeExec(t, f, "UPDATE staff SET pending_review=false WHERE id=$1", staff.ID)
	noticeExec(t, f, `UPDATE accounts SET used=128,balance=1234,commission=567,avatar=decode('abcd','hex') WHERE email=$1`, mail)
	noticeExec(t, f, `INSERT INTO orders(id,account_id,op_key,request_hash,quote,status,created,expires,order_no,payment_ref)
 SELECT 'hidden-order',id,'key','hash','{"plan_name":"双设备","kind":"renew","payable":1900}'::jsonb,'paid',1,2,'20261226123456','hidden-payment' FROM accounts WHERE email=$1`, mail)
	var raw json.RawMessage
	must(t, seat.Do(ctx, "POST", path+"context", empty, &raw))
	for _, secret := range []string{"hidden-order", "20261226123456", "hidden-payment", "password", "token", "commission_debt", "payment_ref"} {
		expect(t, !bytes.Contains(raw, []byte(secret)), "exposed %s", secret)
	}
	var summary struct {
		Environment struct{ OS, Version string }
		Member      bool
		Profile     struct {
			Avatar                                 []byte
			Balance, Commission                    int64
			Email, Plan, State                     string
			Remaining, Quota, Used, Limit, Devices int64
		}
		Orders []struct {
			Number  string
			Payable int64
		}
	}
	must(t, json.Unmarshal(raw, &summary))
	expect(t, summary.Environment.OS == "iOS" && summary.Environment.Version == "1.2.3", "missing source %+v", summary.Environment)
	p := summary.Profile
	expect(t, summary.Member && p.Email == mail && p.Balance == 1234 && p.Commission == 567 && bytes.Equal(p.Avatar, []byte{0xab, 0xcd}) && p.Plan == "双设备" && p.State == "active" && p.Devices == 1 && p.Limit == 2 && p.Used == 128 && p.Remaining == (1<<30)-128, "bad profile %+v", p)
	expect(t, len(summary.Orders) == 1 && summary.Orders[0].Number == "123456" && summary.Orders[0].Payable == 1900, "bad order projection %+v", summary.Orders)
	expect(t, seat.Do(ctx, "POST", path+"context", map[string]string{"email": mail}, nil) != nil, "client supplied lookup accepted")
	noticeExec(t, f, `INSERT INTO support_messages(thread_id,actor,from_staff,sender,body,op_key,fingerprint,created,round_no)
 SELECT $1,'desk/ai',true,'AI',CASE WHEN n=32 THEN '验证码 123456' ELSE 'safe' END,'old-'||n,'',1,1 FROM generate_series(1,32) n`, th.ID)
	must(t, seat.Do(ctx, "POST", path+"close", nil, nil))
	expect(t, seat.Do(ctx, "POST", path+"context", empty, nil) != nil, "closed context leaked")
	send("again")
	must(t, seat.Do(ctx, "POST", path+"claim", nil, nil))
	var page api.ChatPage
	must(t, seat.Do(ctx, "POST", "/v1/admin/support/messages", api.ChatCursor{Thread: th.ID}, &page))
	expect(t, len(page.Messages) == 1, "live endpoint exposed archived messages")
	caps := func(value string) {
		t.Helper()
		noticeExec(t, f, `INSERT INTO notification_duty(staff_id,capabilities) VALUES($1,$2::text::text[]) ON CONFLICT(staff_id) DO UPDATE SET capabilities=excluded.capabilities`, staff.ID, value)
	}
	caps("{orders}")
	must(t, seat.Do(ctx, "POST", path+"context", empty, &raw))
	expect(t, !bytes.Contains(raw, []byte("environment")) && !bytes.Contains(raw, []byte("profile")) && bytes.Contains(raw, []byte("orders")), "orders-only leaked profile")
	expect(t, seat.Do(ctx, "POST", path+"history", empty, nil) != nil, "orders-only exposed transcript")
	caps("{profile}")
	must(t, seat.Do(ctx, "POST", path+"context", empty, &raw))
	expect(t, bytes.Contains(raw, []byte("profile")) && !bytes.Contains(raw, []byte("orders")), "profile-only exposed billing")
	var h struct {
		Round  int
		Rounds []struct {
			Round, Count int
			Channel      string
		}
		Messages []struct {
			Seq          int64
			Source, Text string
		}
		More bool
	}
	must(t, seat.Do(ctx, "POST", path+"history", empty, &h))
	expect(t, h.Round == 1 && len(h.Rounds) == 1 && h.Rounds[0].Channel == "client" && h.Rounds[0].Count == 33 && h.More && len(h.Messages) == 30, "page metadata %+v", h)
	expect(t, h.Messages[29].Source == "ai" && h.Messages[29].Text == "（历史敏感信息已隐藏）", "private history leaked")
	before := h.Messages[0].Seq
	must(t, seat.Do(ctx, "POST", path+"history", map[string]int64{"before": before, "round": 1}, &h))
	expect(t, len(h.Messages) == 3 && !h.More && h.Messages[0].Source == "user" && h.Messages[2].Seq < before, "older messages %+v", h)
	expect(t, seat.Do(ctx, "POST", path+"history", map[string]int64{"round": 2}, nil) != nil, "current history exposed")
	caps("{}")
	expect(t, seat.Do(ctx, "POST", path+"context", empty, nil) != nil, "empty capabilities exposed profile")
	caps("{profile}")
	must(t, seat.Do(ctx, "POST", path+"release", nil, nil))
	expect(t, seat.Do(ctx, "POST", path+"history", empty, nil) != nil, "former seat retained history")
}

func TestDeskLinkInFlight(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t, time.Minute)
	enableWorkerModel(t, f)
	seat, _ := f.staffAccount(t, "linkagent", "support")
	member := f.device(t)
	_, err := member.Login(ctx, mail, pass, "Mobile")
	must(t, err)
	var m, g api.Thread
	must(t, member.Do(ctx, "POST", "/v1/support/open", nil, &m))
	must(t, member.Do(ctx, "POST", "/v1/support/send", api.ChatPost{Thread: m.ID, Key: "one", Text: "如何切换节点"}, nil))
	started, release := make(chan struct{}), make(chan struct{})
	f.svc.AssistantTransport = aiHTTP(func(r *http.Request) (*http.Response, error) {
		close(started)
		select {
		case <-release:
			return workerReply()
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
	})
	done := make(chan error, 1)
	go func() { _, err := f.svc.ProcessDeskAI(ctx); done <- err }()
	select {
	case <-started:
	case err := <-done:
		t.Fatalf("inference not reached: %v", err)
	case <-time.After(4 * time.Second):
		t.Fatal("inference did not start")
	}
	guest := f.guestClient(t)
	must(t, guest.Do(ctx, "POST", "/v1/support/open", nil, &g))
	must(t, guest.Do(ctx, "POST", "/v1/support/send", api.ChatPost{Thread: g.ID, Key: "one", Text: "转人工"}, nil))
	path := "/v1/admin/support/" + g.ID + "/"
	must(t, seat.Do(ctx, "POST", path+"claim", nil, nil))
	var guestData map[string]any
	must(t, seat.Do(ctx, "POST", path+"context", struct{}{}, &guestData))
	expect(t, guestData["member"] == false && guestData["channel"] == "guest" && guestData["profile"] == nil && guestData["orders"] == nil, "invalid guest card")
	noticeExec(t, f, "UPDATE notification_waiting SET waiting_since=42 WHERE thread_id=$1", g.ID)
	// Both automations used the same idempotency key before login.
	noticeExec(t, f, `INSERT INTO support_messages(thread_id,actor,from_staff,sender,body,op_key,fingerprint,created)
 SELECT id,'desk/system',true,'系统','欢迎','welcome-1','',1 FROM support_threads WHERE id IN ($1,$2)`, m.ID, g.ID)
	web := guest
	web.Token = ""
	pub, err := web.Key.PublicKey()
	must(t, err)
	var session api.Session
	must(t, web.Do(ctx, "POST", "/v1/auth/web", api.Login{Email: mail, Name: "Browser", Password: pass, Public: pub}, &session))
	web.Token = session.Token
	var merged api.Thread
	err = web.Do(ctx, "POST", "/v1/support/link", api.Code{Code: guest.Token}, &merged)
	close(release)
	must(t, err)
	must(t, <-done)
	expect(t, merged.ID == m.ID && merged.Member && !merged.Assigned && merged.State == "waiting" && merged.WaitingSince == 42, "lost waiting state %+v", merged)
	noticeCount(t, f, "SELECT count(*) FROM desk_ai_jobs", 0)
	noticeCount(t, f, "SELECT count(*) FROM support_messages WHERE actor='desk/ai'", 0)
	noticeCount(t, f, "SELECT count(*) FROM support_messages WHERE thread_id=$1 AND round_no=1 AND NOT from_staff", 2, m.ID)
	noticeCount(t, f, "SELECT count(*) FROM support_messages WHERE thread_id=$1 AND actor='desk/system' AND body='欢迎'", 2, m.ID)
	noticeCount(t, f, "SELECT count(*) FROM support_threads WHERE id=$1 AND human_only AND NOT ai_active", 1, m.ID)
	for _, id := range []string{m.ID, g.ID} {
		for _, op := range []string{"context", "history"} {
			expect(t, seat.Do(ctx, "POST", "/v1/admin/support/"+id+"/"+op, struct{}{}, nil) != nil, "former visitor seat retained access")
		}
	}
}

func TestDeskSpeakerPortrait(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t, time.Minute)
	seat, agent := f.staffAccount(t, "portraitagent", "support")
	member := f.device(t)
	_, err := member.Login(ctx, mail, pass, "Mobile")
	must(t, err)
	var th api.Thread
	must(t, member.Do(ctx, "POST", "/v1/support/open", nil, &th))
	must(t, member.Do(ctx, "POST", "/v1/support/send", api.ChatPost{Thread: th.ID, Key: "customer-only", Text: "转人工"}, nil))
	must(t, seat.Do(ctx, "POST", "/v1/admin/support/"+th.ID+"/claim", nil, nil))
	noticeExec(t, f, "UPDATE accounts SET avatar=decode('abcd','hex') WHERE id=(SELECT account_id FROM staff WHERE id=$1)", agent.ID)
	var profile api.Staff
	must(t, seat.Do(ctx, "GET", "/v1/admin/me", nil, &profile))
	expect(t, profile.ID == agent.ID && bytes.Equal(profile.Avatar, []byte{0xab, 0xcd}), "incorrect desk profile photo")
	for _, k := range []string{"desk-only1", "desk-only2"} {
		must(t, seat.Do(ctx, "POST", "/v1/admin/support/send", api.ChatPost{Thread: th.ID, Key: k, Text: "你好"}, nil))
	}
	var page api.ChatPage
	must(t, member.Do(ctx, "POST", "/v1/support/messages", api.ChatCursor{Thread: th.ID}, &page))
	expect(t, len(page.Portraits) == 1 && len(page.Speakers) == 2 && len(page.OwnKeys) == 1, "unexpected presentation %+v", page)
	for _, key := range page.Speakers {
		expect(t, bytes.Equal(page.Portraits[key], []byte{0xab, 0xcd}), "wrong photo")
	}
	page.Thread = api.Thread{} // OwnerID is part of the existing consent protocol.
	raw, _ := json.Marshal(page)
	expect(t, !bytes.Contains(raw, []byte("desk-only")) && !bytes.Contains(raw, []byte(agent.ID)), "private staff data disclosed")
}
