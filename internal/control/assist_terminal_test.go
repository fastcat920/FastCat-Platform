package control_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"fastcat.local/platform/api"
)

// Real signed clients, native bridge, panel, PostgreSQL and loopback QUIC.
// No installed application, physical device or external account is involved.
func TestAssistanceTerminal(t *testing.T) {
	f := newFixture(t, time.Minute)
	f.node(t)
	f.staffAccount(t, "bridge", "support")
	user := f.openTerminal(t, false, localKey{f.device(t).Key.(signer)}, "")
	seat := f.openTerminal(t, true, localKey{f.device(t).Key.(signer)}, "")
	callTerminal(t, user, "login", api.Login{Email: mail, Password: pass}, nil)
	callTerminal(t, seat, "login", api.Login{Email: "bridge@example.invalid", Password: "Dedicated-test-only-bridge"}, nil)
	var th api.Thread
	callTerminal(t, user, "supportOpen", nil, &th)
	callTerminal(t, user, "supportSend", api.ChatPost{Thread: th.ID, Key: "help", Text: "请协助排查"}, nil)
	callTerminal(t, seat, "claim", map[string]any{"id": th.ID}, nil)
	page := func() api.ChatPage {
		t.Helper()
		var v api.ChatPage
		callTerminal(t, user, "supportMessages", api.ChatCursor{Thread: th.ID}, &v)
		return v
	}
	initial := page()
	expect(t, initial.Remote != nil && len(initial.Remote.Grants) == 0, "unexpected initial assistance control")
	desk := func(in map[string]any) api.AssistState {
		t.Helper()
		in["id"] = th.ID
		in["round"] = th.Round
		var v api.AssistState
		callTerminal(t, seat, "deskAssist", in, &v)
		return v
	}
	status := func() api.AssistState { t.Helper(); return desk(map[string]any{"action": "state"}) }
	devices := status().Devices
	expect(t, len(devices) == 1, "missing terminal")
	consent := func(scope, operation string) api.AssistGrant {
		t.Helper()
		desk(map[string]any{"action": "request", "scope": scope, "operation": operation, "target": devices[0].Target, "key": scope + operation})
		p := page()
		expect(t, p.Remote != nil && p.Thread.AssistRevision > 0, "missing request")
		var current api.AssistGrant
		for _, g := range p.Remote.Grants {
			if g.Current && g.State == "pending" {
				current = g
			}
		}
		expect(t, current.ID != "" && current.Seq > 0 && current.Seq == p.Messages[len(p.Messages)-1].Seq, "missing explanation before prompt")
		noticeExec(t, f, "UPDATE assist_grants SET created=created-4 WHERE id=$1", current.ID)
		callTerminal(t, user, "supportRemote", api.AssistCommand{Thread: th.ID, Round: th.Round, Action: "allow", Request: current.ID}, nil)
		return current
	}
	wait := func(id string, previous string) api.AssistTask {
		t.Helper()
		deadline := time.Now().Add(12 * time.Second)
		for time.Now().Before(deadline) {
			for _, task := range status().Tasks {
				if task.Request == id && task.ID != previous && task.Finished != 0 {
					return task
				}
			}
			time.Sleep(time.Millisecond * 50)
		}
		t.Fatal("missing task receipt")
		return api.AssistTask{}
	}
	basic := consent("basic", "")
	job := wait(basic.ID, "")
	expect(t, job.State == "done" && job.Report != nil && job.Report.Valid("basic"), "basic report failed")
	noticeExec(t, f, "UPDATE assist_tasks SET created=created-20 WHERE id=$1", job.ID)
	desk(map[string]any{"action": "run", "key": "again", "request": basic.ID})
	page()
	expect(t, wait(basic.ID, job.ID).State == "done", "recheck did not sync")
	deep := consent("deep", "")
	full := wait(deep.ID, "")
	expect(t, full.Report != nil && full.Report.Valid("deep") && full.Report.Checks[7].State == "ok" && full.Finding != nil && full.Finding.Issue == "reachable", "local handshake failed %+v", full.Finding)
	raw, _ := json.Marshal(full)
	for _, piece := range []string{mail, f.line.Address, "127.0.0.1", f.line.ServerName, pass} {
		expect(t, !strings.Contains(string(raw), piece), "unsafe report detail")
	}
	compact := page()
	for _, v := range compact.Remote.Tasks {
		expect(t, v.Report == nil && v.Finding == nil && v.Detail == "", "history returned a full report")
	}
	repair := consent("repair", "refresh_routes")
	done := wait(repair.ID, "")
	expect(t, done.State == "done" && done.Report == nil, "repair failed: %s", done.State)
	state := user.Invoke("networkSync", `{}`)
	expect(t, strings.Contains(state, f.line.Name) && !strings.Contains(state, f.line.Address), "cache not applied")
	callTerminal(t, user, "supportRemote", api.AssistCommand{Thread: th.ID, Round: th.Round, Action: "revoke", Request: basic.ID}, nil)
	callTerminal(t, seat, "close", map[string]string{"id": th.ID}, nil)
	noticeCount(t, f, "SELECT count(*) FROM assist_grants WHERE thread_id=$1 AND state IN ('granted','pending','later')", 0, th.ID)
	callTerminal(t, user, "logout", nil, nil)
	expect(t, user.SavedSession() == "", "member session retained")
}

func TestAssistanceTerminalAI(t *testing.T) {
	f := newFixture(t, time.Minute)
	f.node(t)
	enableWorkerModel(t, f)
	f.svc.AssistantTransport = aiHTTP(func(*http.Request) (*http.Response, error) {
		t.Error("no external model for consent or diagnostics")
		return nil, http.ErrNotSupported
	})
	user := f.openTerminal(t, false, localKey{f.device(t).Key.(signer)}, "")
	callTerminal(t, user, "login", api.Login{Email: mail, Password: pass}, nil)
	var th api.Thread
	callTerminal(t, user, "supportOpen", nil, &th)
	callTerminal(t, user, "supportSend", api.ChatPost{Thread: th.ID, Key: "sdk-basic", Text: "VPN 连不上"}, nil)
	read := func() api.AssistState {
		t.Helper()
		var s api.AssistState
		callTerminal(t, user, "supportRemote", api.AssistCommand{Thread: th.ID, Round: th.Round, Action: "state"}, &s)
		return s
	}
	wait := func(scope string) api.AssistTask {
		t.Helper()
		deadline := time.Now().Add(12 * time.Second)
		for time.Now().Before(deadline) {
			for _, task := range read().Tasks {
				if task.Scope == scope && task.Finished > 0 {
					return task
				}
			}
			time.Sleep(40 * time.Millisecond)
		}
		t.Fatal("missing report for " + scope)
		return api.AssistTask{}
	}
	for step, scope := range []string{"basic", "deep"} {
		var page api.ChatPage
		callTerminal(t, user, "supportMessages", api.ChatCursor{Thread: th.ID}, &page)
		expect(t, page.Remote != nil && len(page.Remote.Grants) == step+1 && len(page.Remote.Tasks) == step, "missing pending step %s", scope)
		g := page.Remote.Grants[0]
		expect(t, g.Actor == "ai" && g.Current && g.Scope == scope && g.Seq > 0 && g.State == "pending", "wrong next step %s", scope)
		noticeExec(t, f, "UPDATE assist_grants SET created=created-5 WHERE id=$1", g.ID)
		callTerminal(t, user, "supportRemote", api.AssistCommand{Thread: th.ID, Round: th.Round, Action: "allow", Request: g.ID}, nil)
		j := wait(scope)
		expect(t, j.State == "done" && j.Report != nil && j.Report.Valid(scope) && j.Finding != nil, "invalid %s report", scope)
		if step == 1 {
			expect(t, j.Finding.Issue == "reachable" && j.Report.Checks[7].State == "ok", "missing loopback result")
		}
	}
	v := read()
	expect(t, len(v.Grants) == 2 && len(v.Tasks) == 2 && len(v.Events) > 0, "unexpected automatic repair")
	noticeExec(t, f, "UPDATE accounts SET suspended=true WHERE email=$1", mail)
	noticeExec(t, f, "UPDATE accounts SET suspended=false WHERE email=$1", mail)
	noticeCount(t, f, "SELECT count(*) FROM assist_grants WHERE state='cancelled'", 2)
	// Re-extending a window cannot re-expose an expired event. Both edits
	// leave the stored test data intact for the regular maintenance job.
	now := time.Now().Unix()
	manager, _ := f.staffAccount(t, "retention", "manager")
	noticeExec(t, f, `UPDATE assist_tasks SET report=jsonb_set(report,'{events}','[{"action":"select","code":"ok","count":1,"minutes_ago":4}]'),finished=$1`, now-2*86400)
	for _, days := range []int{1, 7} {
		var out struct {
			Policy map[string]any `json:"policy"`
		}
		must(t, manager.Do(t.Context(), "GET", "/v1/admin/assistance", nil, &out))
		out.Policy["log_days"] = days
		must(t, manager.Do(t.Context(), "POST", "/v1/admin/assistance", out.Policy, nil))
		noticeCount(t, f, `SELECT count(*) FROM assist_tasks WHERE report ? 'events'`, 2)
		for _, task := range read().Tasks {
			expect(t, task.Report != nil && len(task.Report.Events) == 0 && task.Finding != nil, "window change exposed expired events")
		}
	}
	// Simulate old data, checking read-time redaction before scheduled cleanup.
	noticeExec(t, f, `UPDATE assist_tasks SET report=jsonb_set(report,'{events}','[{"action":"select","code":"ok","count":1,"minutes_ago":4}]'),finished=$1`, now-8*86400)
	for _, task := range read().Tasks {
		expect(t, task.Report != nil && len(task.Report.Events) == 0 && task.Finding != nil, "expired logs returned")
	}
	must(t, f.svc.Maintain(t.Context(), now))
	noticeCount(t, f, `SELECT count(*) FROM assist_tasks WHERE report IS NOT NULL AND NOT(report ? 'events')`, 2)
	noticeExec(t, f, "UPDATE assist_tasks SET finished=$1", now-31*86400)
	v = read()
	expect(t, len(v.Tasks) == 2 && len(v.Events) > 0, "lost audit")
	for _, task := range v.Tasks {
		expect(t, task.Report == nil && task.Finding == nil && task.Detail == "", "expired report returned")
	}
	must(t, f.svc.Maintain(t.Context(), now))
	noticeCount(t, f, "SELECT count(*) FROM assist_tasks WHERE report IS NULL AND finding IS NULL AND related_line=''", 2)
	noticeExec(t, f, "UPDATE assist_grants SET created=$1", now-181*86400)
	v = read()
	expect(t, len(v.Grants)+len(v.Tasks)+len(v.Events) == 0, "expired audit returned")
	must(t, f.svc.Maintain(t.Context(), now))
	for _, table := range []string{"assist_grants", "assist_tasks", "assist_events"} {
		noticeCount(t, f, "SELECT count(*) FROM "+table, 0)
	}
}
