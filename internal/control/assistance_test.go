package control_test

import (
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/control"
)

func TestAssistanceBoundConsent(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	desk, staff := f.staffAccount(t, "assistdesk", "support")
	a, b := f.device(t), f.device(t)
	session, e := a.Login(ctx, mail, pass, "first")
	must(t, e)
	_, e = b.Login(ctx, mail, pass, "second")
	must(t, e)
	var th api.Thread
	must(t, a.Do(ctx, "POST", "/v1/support/open", nil, &th))
	must(t, a.Do(ctx, "POST", "/v1/support/send", api.ChatPost{Thread: th.ID, Key: "start", Text: "请求协助"}, nil))
	base := "/v1/admin/support/" + th.ID + "/"
	must(t, desk.Do(ctx, "POST", base+"claim", nil, nil))
	path := "/v1/support/assist"
	var out api.AssistState
	status := api.AssistCommand{Thread: th.ID, Round: th.Round, Action: "state", Version: 1}
	must(t, a.Do(ctx, "POST", path, status, &out))
	must(t, desk.Do(ctx, "POST", base+"assist", api.AssistCommand{Action: "state", Round: th.Round}, &out))
	expect(t, len(out.Devices) == 1 && out.Devices[0].Target != session.Device && out.Devices[0].Target != session.Token, "alias missing")
	req := api.AssistCommand{Round: th.Round, Action: "request", Target: out.Devices[0].Target, Scope: "basic", Key: "basic1"}
	request := func() error { return desk.Do(ctx, "POST", base+"assist", req, &out) }
	must(t, request())
	must(t, request())
	expect(t, len(out.Grants) == 1 && out.Grants[0].State == "pending", "not idempotent")
	in := api.AssistCommand{Round: th.Round, Thread: th.ID, Action: "allow", Request: out.Grants[0].ID}
	decision := func() error { return a.Do(ctx, "POST", path, in, &out) }
	expect(t, decision() != nil, "prompt accepted before warning")
	in.Action = "later"
	must(t, decision())
	in.Action = "allow"
	noticeExec(t, f, "UPDATE assist_grants SET created=created-4 WHERE id=$1", in.Request)
	expect(t, b.Do(ctx, "POST", path, in, nil) != nil, "other device granted")
	must(t, decision())
	until := out.Grants[0].Expires
	expect(t, until-out.Now <= 900 && out.Grants[0].Current && len(out.Events) == 4 && out.Events[0].Event == "queued" && out.Events[1].Event == "granted", "bad authority")
	must(t, decision())
	expect(t, out.Grants[0].Expires == until, "retry renewed")
	in.Action = "revoke"
	must(t, b.Do(ctx, "POST", path, in, nil))
	in.Action = "allow"
	expect(t, decision() != nil, "replayed revoked")
	req.Scope = "repair"
	req.Operation = "shell"
	req.Key = "other"
	expect(t, request() != nil, "unknown operation")
	req.Scope = "deep"
	req.Operation = ""
	must(t, request())
	in.Request = out.Grants[0].ID
	in.Action = "decline"
	must(t, decision())
	req.Key = "again"
	expect(t, request() != nil, "nag after refusal")
	req.Scope = "basic"
	req.Key = "fresh"
	must(t, request())
	noticeExec(t, f, "UPDATE support_threads SET assigned=NULL WHERE id=$1", th.ID)
	noticeExec(t, f, "UPDATE support_threads SET assigned=$2 WHERE id=$1", th.ID, staff.ID)
	noticeCount(t, f, "SELECT count(*) FROM assist_grants WHERE state='cancelled' AND thread_id=$1", 1, th.ID)
	req.Key = "seat"
	must(t, request())
	noticeExec(t, f, `INSERT INTO notification_duty(staff_id,capabilities) VALUES($1,'{}') ON CONFLICT(staff_id) DO UPDATE SET capabilities='{}'`, staff.ID)
	expect(t, desk.Do(ctx, "POST", base+"assist", api.AssistCommand{Round: th.Round, Action: "state"}, nil) != nil, "removed capability still read history")
	noticeExec(t, f, "UPDATE notification_duty SET capabilities='{diagnose}' WHERE staff_id=$1", staff.ID)
	noticeCount(t, f, "SELECT count(*) FROM assist_grants WHERE state='cancelled' AND thread_id=$1", 2, th.ID)
	req.Key = "last"
	must(t, request())
	noticeExec(t, f, "UPDATE sessions SET revoked=true WHERE device_id=$1", session.Device)
	must(t, desk.Do(ctx, "POST", base+"assist", api.AssistCommand{Action: "state", Round: th.Round}, &api.AssistState{}))
	noticeCount(t, f, "SELECT count(*) FROM assist_grants WHERE state='cancelled' AND thread_id=$1", 3, th.ID)
}
func TestAssistanceTaskLease(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	seat, _ := f.staffAccount(t, "tasks", "support")
	a, b := f.device(t), f.device(t)
	_, e := a.Login(ctx, mail, pass, "one")
	must(t, e)
	_, e = b.Login(ctx, mail, pass, "two")
	must(t, e)
	var th api.Thread
	must(t, a.Do(ctx, "POST", "/v1/support/open", nil, &th))
	must(t, a.Do(ctx, "POST", "/v1/support/send", api.ChatPost{Thread: th.ID, Key: "msg", Text: "请协助"}, nil))
	base := "/v1/admin/support/" + th.ID + "/"
	must(t, seat.Do(ctx, "POST", base+"claim", nil, nil))
	path := "/v1/support/assist"
	state := api.AssistCommand{Thread: th.ID, Round: th.Round, Action: "state", Version: 1}
	var o api.AssistState
	must(t, a.Do(ctx, "POST", path, state, &o))
	fetch := func() api.AssistState {
		var v api.AssistState
		must(t, seat.Do(ctx, "POST", base+"assist", api.AssistCommand{Round: th.Round, Action: "state"}, &v))
		return v
	}
	target := fetch().Devices[0].Target
	create := func(scope, op string) api.AssistTask {
		var v api.AssistState
		must(t, seat.Do(ctx, "POST", base+"assist", api.AssistCommand{Round: th.Round, Action: "request", Scope: scope, Operation: op, Key: scope, Target: target}, &v))
		noticeExec(t, f, "UPDATE assist_grants SET created=created-5 WHERE thread_id=$1 AND state='pending'", th.ID)
		var id string
		for _, g := range v.Grants {
			if g.State == "pending" {
				id = g.ID
			}
		}
		must(t, a.Do(ctx, "POST", path, api.AssistCommand{Thread: th.ID, Round: th.Round, Action: "allow", Request: id}, &o))
		for _, j := range o.Tasks {
			if j.Request == id && j.State == "queued" && j.Current {
				return j
			}
		}
		t.Fatal("no scheduled task")
		return api.AssistTask{}
	}
	j := create("basic", "")
	in := api.AssistTaskCommand{Thread: th.ID, Round: th.Round, Task: j.ID, Action: "claim"}
	var ticket api.AssistTicket
	act := func() error { return a.Do(ctx, "POST", path+"/task", in, &ticket) }
	expect(t, b.Do(ctx, "POST", path+"/task", in, nil) != nil, "foreign lease")
	must(t, act())
	first := ticket.Ticket
	expect(t, act() != nil && len(first) == 48, "repeat claim")
	noticeExec(t, f, "UPDATE assist_tasks SET lease_end=1 WHERE id=$1", j.ID)
	expect(t, fetch().Tasks[0].State == "queued", "read not retried")
	must(t, act())
	in.Action = "finish"
	in.Result = "failed"
	in.Ticket = first
	expect(t, act() != nil, "old lease submitted")
	in.Ticket = ticket.Ticket
	in.Result = "done"
	in.Report = &api.AssistReport{}
	for _, k := range []string{"config", "api", "plan", "network", "selection", "vpn"} {
		in.Report.Checks = append(in.Report.Checks, api.AssistCheck{Code: k, State: "ok"})
	}
	in.Report.Events = []api.AssistLog{{Action: "connect", Code: "ok", Count: 1}}
	expect(t, act() != nil, "basic leaked log")
	in.Report.Events = nil
	in.Report.Checks[0].State = "private@example.invalid"
	expect(t, act() != nil, "free content accepted")
	in.Report.Checks[0].State = "ok"
	must(t, act())
	saved := fetch().Tasks[0]
	expect(t, saved.Report != nil && saved.Report.Valid("basic"), "report not available")
	noticeExec(t, f, "UPDATE assist_tasks SET finished=1 WHERE id=$1", j.ID)
	expect(t, fetch().Tasks[0].Report == nil, "expired report available")
	expect(t, act() != nil, "duplicate receipt")
	j = create("repair", "refresh_routes")
	in = api.AssistTaskCommand{Thread: th.ID, Round: th.Round, Task: j.ID, Action: "claim"}
	must(t, act())
	noticeExec(t, f, "UPDATE assist_tasks SET lease_end=1 WHERE id=$1", j.ID)
	fetch()
	noticeCount(t, f, "SELECT count(*) FROM assist_tasks WHERE id=$1 AND state='unconfirmed'", 1, j.ID)
	expect(t, act() != nil, "repair reissued")
	j = create("deep", "")
	in.Task = j.ID
	must(t, act())
	must(t, a.Do(ctx, "POST", path, api.AssistCommand{Thread: th.ID, Round: th.Round, Action: "revoke", Request: j.Request}, nil))
	in.Action = "finish"
	in.Ticket = ticket.Ticket
	in.Result = "failed"
	expect(t, act() != nil, "post-revocation submission")
	noticeCount(t, f, "SELECT count(*) FROM assist_tasks WHERE id=$1 AND state='cancelled'", 1, j.ID)
}
func TestAssistanceCenter(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	manager, _ := f.staffAccount(t, "hubmanager", "manager")
	desk, _ := f.staffAccount(t, "hubseat", "support")
	path := "/v1/admin/assistance"
	var out struct {
		Policy map[string]any `json:"policy"`
	}
	expect(t, desk.Do(ctx, "GET", path, nil, nil) != nil, "staff accessed global policy")
	must(t, manager.Do(ctx, "GET", path, nil, &out))
	expect(t, out.Policy["log_days"] == float64(7), "missing retention")
	out.Policy["report_days"] = 2
	expect(t, manager.Do(ctx, "POST", path, out.Policy, nil) != nil, "invalid retention")
	out.Policy["log_days"] = 1
	out.Policy["ai"] = false
	must(t, manager.Do(ctx, "POST", path, out.Policy, nil))
	expect(t, manager.Do(ctx, "POST", path, out.Policy, nil) != nil, "stale edit")
}

func TestAssistanceAI(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	agent := enableWorkerModel(t, f)
	f.svc.AssistantTransport = aiHTTP(func(r *http.Request) (*http.Response, error) {
		t.Error("unexpected external model request")
		return nil, http.ErrNotSupported
	})
	a := f.device(t)
	_, err := a.Login(ctx, mail, pass, "mobile")
	must(t, err)
	a.LiveAssistance = true
	var th api.Thread
	must(t, a.Do(ctx, "POST", "/v1/support/open", nil, &th))
	send := func(key, body string) {
		t.Helper()
		must(t, a.Do(ctx, "POST", "/v1/support/send", api.ChatPost{Thread: th.ID, Key: key, Text: body}, nil))
	}
	send("hello", "VPN 连不上")
	var p api.ChatPage
	must(t, a.Do(ctx, "POST", "/v1/support/messages", api.ChatCursor{Thread: th.ID}, &p))
	expect(t, p.Remote != nil && len(p.Remote.Grants) == 1 && len(p.Remote.Tasks) == 0, "AI offer absent or started early, state=%s", p.Thread.State)
	g := p.Remote.Grants[0]
	expect(t, g.Actor == "ai" && g.State == "pending" && g.Seq > 0 && g.Current, "bad AI request")
	noticeCount(t, f, "SELECT count(*) FROM desk_ai_jobs", 0)
	noticeExec(t, f, "UPDATE assist_grants SET created=created-5 WHERE id=$1", g.ID)
	path := "/v1/support/assist"
	var v api.AssistState
	must(t, a.Do(ctx, "POST", path, api.AssistCommand{Thread: th.ID, Round: th.Round, Action: "allow", Request: g.ID}, &v))
	expect(t, v.Grants[0].Expires-v.Now == 1800 && len(v.Tasks) == 1, "wrong grant lifetime")
	in := api.AssistTaskCommand{Thread: th.ID, Round: th.Round, Task: v.Tasks[0].ID, Action: "claim"}
	var receipt api.AssistTicket
	must(t, a.Do(ctx, "POST", path+"/task", in, &receipt))
	in.Action = "finish"
	in.Ticket = receipt.Ticket
	in.Result = "done"
	in.Report = &api.AssistReport{CanReset: true}
	for _, k := range []string{"config", "api", "plan", "network", "selection", "vpn"} {
		state := "ok"
		if k == "selection" {
			state = "blocked"
		}
		in.Report.Checks = append(in.Report.Checks, api.AssistCheck{Code: k, State: state})
	}
	must(t, a.Do(ctx, "POST", path+"/task", in, nil))
	fetch := func() api.AssistState {
		t.Helper()
		var dst api.AssistState
		must(t, a.Do(ctx, "POST", path, api.AssistCommand{Thread: th.ID, Round: th.Round, Action: "state"}, &dst))
		return dst
	}
	out := fetch()
	expect(t, len(out.Grants) == 2 && len(out.Tasks) == 1, "next step was missing or executed without approval")
	var repair api.AssistGrant
	for _, g := range out.Grants {
		if g.Scope == "repair" {
			repair = g
		}
	}
	expect(t, repair.State == "pending" && repair.Operation == "reset_selection", "incorrect repair request")
	finding := out.Tasks[0].Finding
	expect(t, finding != nil && finding.Issue == "selection" && strings.Contains(finding.Guide, "切换节点") && strings.Contains(out.Tasks[0].Detail, deskWorkerAnswer), "finding: %+v", finding)
	noticeExec(t, f, "UPDATE assist_grants SET created=created-5 WHERE id=$1", repair.ID)
	must(t, a.Do(ctx, "POST", path, api.AssistCommand{Thread: th.ID, Round: th.Round, Action: "allow", Request: repair.ID}, &v))
	var job string
	for _, task := range v.Tasks {
		if task.Request == repair.ID {
			job = task.ID
		}
	}
	in = api.AssistTaskCommand{Thread: th.ID, Round: th.Round, Task: job, Action: "claim"}
	must(t, a.Do(ctx, "POST", path+"/task", in, &receipt))
	in.Action = "finish"
	in.Ticket = receipt.Ticket
	in.Result = "done"
	in.Report = &api.AssistReport{}
	expect(t, a.Do(ctx, "POST", path+"/task", in, nil) != nil, "report on repair")
	in.Report = nil
	must(t, a.Do(ctx, "POST", path+"/task", in, nil))
	expect(t, a.Do(ctx, "POST", path+"/task", in, nil) != nil, "replayed repair")
	noticeCount(t, f, "SELECT count(*) FROM assist_grants WHERE state='used' AND id=$1", 1, repair.ID)
	noticeExec(t, f, "UPDATE support_ai_agents SET enabled=false WHERE id=$1", agent)
	noticeExec(t, f, "UPDATE support_ai_agents SET enabled=true WHERE id=$1", agent)
	for _, grant := range fetch().Grants {
		expect(t, grant.State == "cancelled" || grant.State == "used", "inactive agent retained permission")
	}
}
func TestAssistanceAIOptOut(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	enableWorkerModel(t, f)
	a := f.device(t)
	_, err := a.Login(ctx, mail, pass, "mobile")
	must(t, err)
	a.LiveAssistance = true
	var th api.Thread
	must(t, a.Do(ctx, "POST", "/v1/support/open", nil, &th))
	send := func(key, body string) {
		t.Helper()
		must(t, a.Do(ctx, "POST", "/v1/support/send", api.ChatPost{Thread: th.ID, Key: key, Text: body}, nil))
	}
	send("none", "连接失败，不要检查")
	noticeCount(t, f, "SELECT count(*) FROM assist_grants", 0)
	send("ask", "连接失败")
	var page api.ChatPage
	must(t, a.Do(ctx, "POST", "/v1/support/messages", api.ChatCursor{Thread: th.ID}, &page))
	expect(t, page.Remote != nil && len(page.Remote.Grants) == 1, "missing request")
	must(t, a.Do(ctx, "POST", "/v1/support/assist", api.AssistCommand{Thread: th.ID, Round: th.Round, Action: "decline", Request: page.Remote.Grants[0].ID}, nil))
	send("next", "VPN 连不上")
	send("takeover", "连不上，转人工")
	noticeCount(t, f, "SELECT count(*) FROM assist_grants", 1)
	noticeCount(t, f, "SELECT count(*) FROM assist_tasks", 0)
}

func TestAssistanceTargetReminder(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	mock := testPushConfig(t, f)
	f.svc.Push.Transport = aiHTTP(func(r *http.Request) (*http.Response, error) {
		limit, err := strconv.ParseInt(r.Header.Get("apns-expiration"), 10, 64)
		if err != nil || limit > time.Now().Unix()+300 || !strings.HasSuffix(r.URL.Path, strings.Repeat("da", 32)) {
			t.Error("wrong recipient or TTL")
		}
		return mock.RoundTrip(r)
	})
	desk, _ := f.staffAccount(t, "assist-notice", "support")
	must(t, f.admin.Do(ctx, "POST", pushBase+"user_apns/save", pushInput(0, appleKey(t)), nil))
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/notifications/rule", pushData{"kind": "support.reply", "rule": pushData{"channels": []string{"push"}, "enabled": true, "mode": "parallel"}}, nil))
	a, b := f.device(t), f.device(t)
	_, err := a.Login(ctx, mail, pass, "mobile")
	must(t, err)
	_, err = b.Login(ctx, mail, pass, "other")
	must(t, err)
	a.LiveAssistance = true
	b.LiveAssistance = true
	var th api.Thread
	must(t, a.Do(ctx, "POST", "/v1/support/open", nil, &th))
	must(t, a.Do(ctx, "POST", "/v1/support/send", api.ChatPost{Thread: th.ID, Key: "q", Text: "连接失败"}, nil))
	base := "/v1/admin/support/" + th.ID + "/"
	must(t, desk.Do(ctx, "POST", base+"claim", nil, nil))
	const path = "/v1/account/notifications/push/register"
	reg := api.PushRegistration{DeviceID: "assistance-mobile-phone", Provider: "apns", Enabled: true, Token: strings.Repeat("da", 32), Environment: "sandbox", Platform: "ios", ChatPreview: true}
	must(t, a.Do(ctx, "POST", path, reg, nil))
	reg.DeviceID = "assistance-other-phone"
	reg.Token = strings.Repeat("bc", 32)
	must(t, b.Do(ctx, "POST", path, reg, nil))
	var v api.AssistState
	must(t, a.Do(ctx, "GET", "/v1/support/status", nil, nil))
	read := func() {
		t.Helper()
		must(t, desk.Do(ctx, "POST", base+"assist", api.AssistCommand{Round: th.Round, Action: "state"}, &v))
	}
	read()
	expect(t, len(v.Devices) == 1, "wrong initial devices")
	target := v.Devices[0].Target
	must(t, b.Do(ctx, "GET", "/v1/support/status", nil, nil))
	read()
	expect(t, len(v.Devices) == 2, "missing second device")
	req := func(key string) string {
		t.Helper()
		must(t, desk.Do(ctx, "POST", base+"assist", api.AssistCommand{Round: th.Round, Action: "request", Target: target, Scope: "basic", Key: key}, &v))
		for _, g := range v.Grants {
			if g.State == "pending" {
				return g.ID
			}
		}
		t.Fatal("no pending grant")
		return ""
	}
	cancel := func(id string) {
		t.Helper()
		must(t, desk.Do(ctx, "POST", base+"assist", api.AssistCommand{Round: th.Round, Action: "cancel", Request: id}, nil))
	}
	drain := func(id string) {
		t.Helper()
		noticeExec(t, f, "UPDATE push_jobs SET due=1 WHERE assist_grant=$1", id)
		ok, err := control.ProcessOnePush(f.svc, ctx)
		must(t, err)
		expect(t, ok, "missing scheduled notice")
	}
	first := req("a")
	noticeCount(t, f, "SELECT count(*) FROM push_jobs WHERE assist_grant=$1", 1, first)
	// Reading on another device does not consume the target device's request.
	must(t, b.Do(ctx, "POST", "/v1/support/messages", api.ChatCursor{Thread: th.ID}, nil))
	noticeExec(t, f, "UPDATE support_threads SET member_seen=latest WHERE id=$1", th.ID)
	drain(first)
	expect(t, len(mock.payloads) == 1 && mock.paths[0] == "api.sandbox.push.apple.com" && strings.Contains(mock.payloads[0], "待确认") && !strings.Contains(mock.payloads[0], "（"+target[:6]+"）") && !strings.Contains(mock.payloads[0], "assist-notice"), "incorrect target or leaked data")
	cancel(first)
	second := req("b")
	cancel(second)
	drain(second)
	expect(t, len(mock.payloads) == 1, "sent after cancellation")
	third := req("c")
	must(t, a.Do(ctx, "POST", "/v1/support/messages", api.ChatCursor{Thread: th.ID}, nil))
	noticeCount(t, f, "SELECT count(*) FROM push_jobs WHERE assist_grant=$1 AND state='skipped'", 1, third)
}
func TestAssistanceHandoff(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	enableWorkerModel(t, f)
	a := f.device(t)
	a.LiveAssistance = true
	_, err := a.Login(ctx, mail, pass, "member")
	must(t, err)
	desk, _ := f.staffAccount(t, "seat-1", "support")
	var th api.Thread
	must(t, a.Do(ctx, "POST", "/v1/support/open", nil, &th))
	must(t, a.Do(ctx, "POST", "/v1/support/send", api.ChatPost{Thread: th.ID, Key: "q", Text: "连接失败"}, nil))
	var v api.AssistState
	must(t, a.Do(ctx, "POST", "/v1/support/assist", api.AssistCommand{Thread: th.ID, Round: th.Round, Action: "state"}, &v))
	expect(t, len(v.Grants) == 1, "AI offer missing")
	ai := v.Grants[0]
	noticeExec(t, f, "UPDATE assist_grants SET created=created-5 WHERE id=$1", ai.ID)
	must(t, a.Do(ctx, "POST", "/v1/support/assist", api.AssistCommand{Thread: th.ID, Round: th.Round, Action: "allow", Request: ai.ID}, &v))
	base := "/v1/admin/support/" + th.ID + "/"
	must(t, desk.Do(ctx, "POST", base+"claim", nil, nil))
	must(t, desk.Do(ctx, "POST", base+"assist", api.AssistCommand{Round: th.Round, Action: "state"}, &v))
	expect(t, v.Grants[0].State == "cancelled" && v.Tasks[0].State == "cancelled" && v.Tasks[0].Source != "" && len(v.Events) >= 5, "incomplete handoff")
	expect(t, desk.Do(ctx, "POST", base+"assist", api.AssistCommand{Round: th.Round, Action: "run", Request: ai.ID, Key: "repeat"}, nil) != nil, "reused AI authority")
	var summary map[string]string
	must(t, desk.Do(ctx, "POST", base+"summary", nil, &summary))
	expect(t, strings.Contains(summary["text"], "重新请求") && !strings.Contains(summary["text"], ai.Target), "unsafe or absent handoff")
	must(t, desk.Do(ctx, "POST", base+"assist", api.AssistCommand{Round: th.Round, Action: "request", Target: ai.Target, Scope: "basic", Key: "own"}, nil))
	noticeCount(t, f, "SELECT count(*) FROM assist_grants WHERE actor='staff' AND state='pending'", 1)
}

func TestAssistanceLegacySwitch(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	manager, _ := f.staffAccount(t, "legacymgr", "manager")
	desk, seat := f.staffAccount(t, "legacyhelp", "support")
	a := f.device(t)
	_, err := a.Login(ctx, mail, pass, "old")
	must(t, err)
	var th api.Thread
	must(t, a.Do(ctx, "POST", "/v1/support/open", nil, &th))
	must(t, a.Do(ctx, "POST", "/v1/support/send", api.ChatPost{Thread: th.ID, Key: "first", Text: "请协助"}, nil))
	base := "/v1/admin/support/" + th.ID + "/"
	must(t, desk.Do(ctx, "POST", base+"claim", nil, nil))
	grant := func(scope string, seconds int64) error {
		return a.Do(ctx, "POST", "/v1/support/consent", api.Consent{Thread: th.ID, Owner: seat.ID, Scope: scope, Seconds: seconds}, nil)
	}
	switchPolicy := func(enabled, repair bool) {
		var out struct {
			Policy map[string]any `json:"policy"`
		}
		must(t, manager.Do(ctx, "GET", "/v1/admin/assistance", nil, &out))
		out.Policy["enabled"], out.Policy["repair"] = enabled, repair
		must(t, manager.Do(ctx, "POST", "/v1/admin/assistance", out.Policy, nil))
	}
	must(t, grant("diagnose", 300))
	must(t, grant("refresh", 300))
	switchPolicy(true, false)
	noticeCount(t, f, "SELECT count(*) FROM support_permissions WHERE thread_id=$1", 1, th.ID)
	expect(t, grant("refresh", 300) != nil, "legacy repair bypass")
	must(t, desk.Do(ctx, "POST", base+"diagnose", nil, nil))
	switchPolicy(false, true)
	expect(t, grant("diagnose", 300) != nil && grant("refresh", 300) != nil, "legacy master bypass")
	must(t, grant("diagnose", 0))
	switchPolicy(true, true)
	noticeCount(t, f, "SELECT count(*) FROM support_permissions WHERE thread_id=$1", 0, th.ID)
	expect(t, desk.Do(ctx, "POST", base+"diagnose", nil, nil) != nil, "old permission resurrected")
}
