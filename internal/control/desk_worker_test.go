package control_test

import (
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"fastcat.local/platform/api"
)

const deskWorkerAnswer = "打开首页选择节点即可切换。"

func enableWorkerModel(t *testing.T, f *fixture) string {
	t.Helper()
	type M = map[string]any
	ctx := t.Context()
	create := func(path string, body any) string {
		t.Helper()
		var result api.AIRecord
		must(t, f.admin.Do(ctx, "POST", aiBase+path, body, &result))
		return result.ID
	}
	provider := create("providers", M{"name": "demo", "protocol": "openai", "endpoint": "https://models.example.invalid/v1", "enabled": true, "key": "fake-model-credential"})
	model := create("models", api.AIModel{Provider: provider, Name: "demo", Model: "demo", Kind: "chat", Enabled: true, Default: true, MaxTokens: 512})
	collection := create("collections", api.KnowledgeCollection{Name: "帮助", Enabled: true, AutoReply: true})
	create("documents", api.KnowledgeDocument{Collection: collection, Name: "切换节点", Body: deskWorkerAnswer, Enabled: true})
	agent := create("agents", api.AIAgent{Name: "在线帮助", Instructions: "核对后回复", Profession: "客服", Detail: "standard", Enabled: true, Model: model, Scope: "selected", Collections: []string{collection}})
	var p M
	must(t, f.admin.Do(ctx, "GET", deskPolicyPath, nil, &p))
	p["mode"] = "ai_first"
	p["agentId"] = agent
	must(t, f.admin.Do(ctx, "POST", deskPolicyPath, p, nil))
	return agent
}

func workerReply() (*http.Response, error) {
	body := `{"choices":[{"message":{"content":"` + deskWorkerAnswer + `"}}]}`
	return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
}

func TestDeskWorkerLatestQuestion(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	enableWorkerModel(t, f)
	noticeExec(t, f, `UPDATE desk_policy SET config=config||'{"maxRounds":2}'::jsonb`)
	started, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	f.svc.AssistantTransport = aiHTTP(func(r *http.Request) (*http.Response, error) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		if calls.Add(1) == 1 {
			close(started)
			select {
			case <-release:
			case <-r.Context().Done():
				return nil, r.Context().Err()
			}
		}
		if strings.Contains(string(body), "firstquestion") || strings.Contains(string(body), "newquestion") {
			t.Error("provider received a raw question")
		}
		return workerReply()
	})
	g := f.guestClient(t)
	var th api.Thread
	must(t, g.Do(ctx, "POST", "/v1/support/open", nil, &th))
	send := func(key string) {
		t.Helper()
		must(t, g.Do(ctx, "POST", "/v1/support/send", api.ChatPost{Thread: th.ID, Text: key + " 如何切换节点", Key: key}, nil))
	}
	send("firstquestion")
	noticeCount(t, f, "SELECT count(*) FROM desk_ai_jobs WHERE thread_id=$1", 1, th.ID)
	done := make(chan error, 1)
	go func() { _, err := f.svc.ProcessDeskAI(ctx); done <- err }()
	select {
	case <-started:
	case err := <-done:
		t.Fatalf("provider not reached: %v", err)
	case <-time.After(4 * time.Second):
		t.Fatal("model request did not start")
	}
	found, err := f.svc.ProcessDeskAI(ctx)
	must(t, err)
	expect(t, !found, "a second worker acquired a live lease")
	send("newquestion")
	send("newquestion")
	close(release)
	must(t, <-done)
	noticeCount(t, f, "SELECT count(*) FROM support_messages WHERE actor='desk/ai'", 0)
	noticeCount(t, f, "SELECT count(*) FROM desk_ai_jobs WHERE thread_id=$1 AND lease='' AND seq=(SELECT max(seq) FROM support_messages WHERE thread_id=$1 AND NOT from_staff)", 1, th.ID)
	noticeExec(t, f, "UPDATE desk_ai_jobs SET lease='abandoned',lease_until=1")
	found, err = f.svc.ProcessDeskAI(ctx)
	must(t, err)
	expect(t, found, "expired lease not recovered")
	found, err = f.svc.ProcessDeskAI(ctx)
	must(t, err)
	expect(t, !found && calls.Load() == 2, "duplicate job or extra inference")
	noticeCount(t, f, "SELECT count(*) FROM support_messages WHERE actor='desk/ai' AND body=$1", 1, deskWorkerAnswer)
	noticeCount(t, f, "SELECT count(*) FROM desk_ai_jobs", 0)
	send("second")
	found, err = f.svc.ProcessDeskAI(ctx)
	must(t, err)
	expect(t, found, "second round not processed")
	send("third")
	noticeCount(t, f, "SELECT count(*) FROM support_messages WHERE actor='desk/ai'", 2)
	noticeCount(t, f, "SELECT count(*) FROM support_rounds WHERE handoff='limit'", 1)
	noticeCount(t, f, "SELECT count(*) FROM notification_waiting", 1)
}

func TestDeskWorkerGuards(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	enableWorkerModel(t, f)
	seat, who := f.staffAccount(t, "takeover", "support")
	for _, tc := range []struct {
		name, reason string
		calls        int
	}{
		{"expired", "timeout", 0}, {"policy", "policy", 0}, {"closed", "", 0}, {"takeover", "takeover", 1},
		{"changed", "policy", 1}, {"late", "timeout", 1}, {"failure", "model", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := f.guestClient(t)
			var th api.Thread
			must(t, g.Do(ctx, "POST", "/v1/support/open", nil, &th))
			must(t, g.Do(ctx, "POST", "/v1/support/send", api.ChatPost{Thread: th.ID, Text: "如何切换节点", Key: "ask"}, nil))
			noticeCount(t, f, "SELECT count(*) FROM desk_ai_jobs WHERE thread_id=$1", 1, th.ID)
			expire := func() { noticeExec(t, f, "UPDATE desk_ai_jobs SET deadline=1 WHERE thread_id=$1", th.ID) }
			reconfigure := func() { noticeExec(t, f, "UPDATE desk_policy SET revision=revision+1") }
			switch tc.name {
			case "expired":
				expire()
			case "policy":
				reconfigure()
			case "closed":
				noticeExec(t, f, "UPDATE support_threads SET closed=true WHERE id=$1", th.ID)
			}
			calls := 0
			f.svc.AssistantTransport = aiHTTP(func(r *http.Request) (*http.Response, error) {
				calls++
				switch tc.name {
				case "changed":
					reconfigure()
				case "late":
					expire()
				case "takeover":
					err := seat.Do(ctx, "POST", "/v1/admin/support/"+th.ID+"/claim", nil, nil)
					if err != nil {
						return nil, err
					}
				case "failure":
					return nil, io.ErrUnexpectedEOF
				}
				return workerReply()
			})
			_, err := f.svc.ProcessDeskAI(ctx)
			must(t, err)
			expect(t, calls == tc.calls, "unexpected provider calls: %d", calls)
			noticeCount(t, f, "SELECT count(*) FROM desk_ai_jobs WHERE thread_id=$1", 0, th.ID)
			noticeCount(t, f, "SELECT count(*) FROM support_messages WHERE thread_id=$1 AND actor='desk/ai'", 0, th.ID)
			if tc.name == "takeover" {
				noticeCount(t, f, "SELECT count(*) FROM support_threads WHERE id=$1 AND assigned=$2", 1, th.ID, who.ID)
			}
			if tc.reason != "" {
				noticeCount(t, f, "SELECT count(*) FROM support_rounds WHERE thread_id=$1 AND handoff=$2", 1, th.ID, tc.reason)
			}
		})
	}
}

func TestDeskDirectSimulationAndLive(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	agent := enableWorkerModel(t, f)
	noticeExec(t, f, "UPDATE support_ai_agents SET scope='none',autonomous=true WHERE id=$1", agent)
	f.svc.AssistantTransport = aiHTTP(func(r *http.Request) (*http.Response, error) {
		b, e := io.ReadAll(r.Body)
		if e != nil {
			return nil, e
		}
		if !strings.Contains(string(b), "你好") || !strings.Contains(string(b), "核对后回复") {
			return nil, io.ErrUnexpectedEOF
		}
		return workerReply()
	})
	var a api.AIAnswer
	must(t, f.admin.Do(ctx, "POST", aiBase+"debug", map[string]any{"agent": agent, "revision": 1, "question": "你好", "simulation": true}, &a))
	expect(t, a.Text == deskWorkerAnswer, "simulation mismatch")
	var simulated api.AIAnswer
	must(t, f.admin.Do(ctx, "POST", aiBase+"debug", map[string]any{"agent": agent, "revision": 1, "question": "你好\n继续", "simulation": true, "previous": []string{"不应读取", "验证码", "安卓客户端"}}, &simulated))
	expect(t, simulated.Merged == 2 && len(simulated.Context) == 2 && simulated.Context[0] == "安卓客户端", "wrong filtered simulation %+v", simulated)
	noticeCount(t, f, "SELECT count(*) FROM support_messages", 0)
	g := f.guestClient(t)
	var th api.Thread
	must(t, g.Do(ctx, "POST", "/v1/support/open", nil, &th))
	must(t, g.Do(ctx, "POST", "/v1/support/send", api.ChatPost{Thread: th.ID, Text: "你好", Key: "hello"}, nil))
	_, e := f.svc.ProcessDeskAI(ctx)
	must(t, e)
	noticeCount(t, f, "SELECT count(*) FROM support_messages WHERE thread_id=$1 AND actor='desk/ai' AND body=$2", 1, th.ID, a.Text)
}

func TestDeskConversationBoundary(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	agent := enableWorkerModel(t, f)
	noticeExec(t, f, "UPDATE support_ai_agents SET scope='none',autonomous=true WHERE id=$1", agent)
	g := f.guestClient(t)
	var th api.Thread
	must(t, g.Do(ctx, "POST", "/v1/support/open", nil, &th))
	idx := 0
	send := func(text string) {
		idx++
		must(t, g.Do(ctx, "POST", "/v1/support/send", api.ChatPost{Thread: th.ID, Text: text, Key: strings.Repeat("x", idx)}, nil))
	}
	var raw string
	f.svc.AssistantTransport = aiHTTP(func(r *http.Request) (*http.Response, error) {
		b, e := io.ReadAll(r.Body)
		raw = string(b)
		if e != nil {
			return nil, e
		}
		return workerReply()
	})
	run := func() { raw = ""; ok, e := f.svc.ProcessDeskAI(ctx); must(t, e); expect(t, ok, "no AI job") }
	send("安卓客户端")
	send("如何切换")
	noticeCount(t, f, "SELECT count(*) FROM desk_ai_jobs WHERE thread_id=$1 AND ready_at>statement_timestamp()", 1, th.ID)
	run()
	expect(t, strings.Contains(raw, "安卓客户端") && strings.Contains(raw, "如何切换"), "missing messages in burst")
	send("还有呢")
	run()
	expect(t, strings.Contains(raw, deskWorkerAnswer) && strings.Contains(raw, "还有呢"), "missing context")
	noticeExec(t, f, `UPDATE support_ai_agents SET dialogue=dialogue||'{"turns":0,"minutes":2,"wait_ms":3000,"max_wait_ms":5000}' WHERE id=$1`, agent)
	send("单轮问题")
	run()
	expect(t, !strings.Contains(raw, "还有呢") && strings.Contains(raw, "单轮问题"), "context disabled")
	send("第一次")
	noticeExec(t, f, `UPDATE desk_ai_jobs SET burst_start=statement_timestamp()-interval '6 seconds' WHERE thread_id=$1`, th.ID)
	send("第二次")
	noticeCount(t, f, `SELECT count(*) FROM desk_ai_jobs WHERE thread_id=$1 AND ready_at<=statement_timestamp()`, 1, th.ID)
	run()
	expect(t, strings.Contains(raw, "第一次") && strings.Contains(raw, "第二次"), "merge with memory disabled")
	noticeExec(t, f, "UPDATE support_threads SET latest=latest-130 WHERE id=$1", th.ID)
	send("新会话")
	run()
	expect(t, !strings.Contains(raw, "还有呢") && strings.Contains(raw, "新会话"), "cross-round disclosure")
	noticeCount(t, f, "SELECT count(*) FROM support_rounds WHERE thread_id=$1 AND ended>0", 1, th.ID)
}

func TestDeskHandbackDialogue(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	agent := enableWorkerModel(t, f)
	noticeExec(t, f, "UPDATE support_ai_agents SET scope='none',autonomous=true WHERE id=$1", agent)
	seat, _ := f.staffAccount(t, "return-safe", "support")
	var raw string
	f.svc.AssistantTransport = aiHTTP(func(r *http.Request) (*http.Response, error) {
		b, e := io.ReadAll(r.Body)
		if e != nil {
			return nil, e
		}
		raw = string(b)
		return workerReply()
	})
	for _, resume := range []bool{false, true} {
		noticeExec(t, f, `UPDATE support_ai_agents SET dialogue=jsonb_set(dialogue,'{resume}',to_jsonb($2::boolean)) WHERE id=$1`, agent, resume)
		guest := f.guestClient(t)
		var th api.Thread
		must(t, guest.Do(ctx, "POST", "/v1/support/open", nil, &th))
		path := "/v1/admin/support/" + th.ID + "/"
		must(t, guest.Do(ctx, "POST", "/v1/support/send", api.ChatPost{Thread: th.ID, Key: "first", Text: "安卓客户端"}, nil))
		must(t, seat.Do(ctx, "POST", path+"claim", nil, nil))
		must(t, seat.Do(ctx, "POST", "/v1/admin/support/send", api.ChatPost{Thread: th.ID, Round: 1, Key: "answer", Text: "坐席专用测试文字"}, nil))
		must(t, seat.Do(ctx, "POST", path+"handback", nil, nil))
		must(t, guest.Do(ctx, "POST", "/v1/support/send", api.ChatPost{Thread: th.ID, Key: "second", Text: "怎么切换"}, nil))
		raw = ""
		_, err := f.svc.ProcessDeskAI(ctx)
		must(t, err)
		expect(t, strings.Contains(raw, "怎么切换") && !strings.Contains(raw, "坐席专用测试文字") && strings.Contains(raw, "安卓客户端") == resume, "unexpected handback context resume=%t", resume)
	}
}

func TestDeskBurstWhileGenerating(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t, time.Minute)
	agent := enableWorkerModel(t, f)
	noticeExec(t, f, "UPDATE support_ai_agents SET scope='none',autonomous=true WHERE id=$1", agent)
	guest := f.guestClient(t)
	var th api.Thread
	must(t, guest.Do(ctx, "POST", "/v1/support/open", nil, &th))
	send := func(k, v string) {
		must(t, guest.Do(ctx, "POST", "/v1/support/send", api.ChatPost{Thread: th.ID, Key: k, Text: v}, nil))
	}
	started, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	f.svc.AssistantTransport = aiHTTP(func(r *http.Request) (*http.Response, error) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		if calls.Add(1) == 1 {
			close(started)
			select {
			case <-release:
			case <-r.Context().Done():
				return nil, r.Context().Err()
			}
		} else if !strings.Contains(string(body), "第二批") || !strings.Contains(string(body), "补充说明") {
			t.Error("lost follow-up")
		}
		return workerReply()
	})
	send("first", "第一批")
	noticeExec(t, f, "UPDATE desk_ai_jobs SET burst_start=statement_timestamp()-interval '12 seconds' WHERE thread_id=$1", th.ID)
	done := make(chan error, 1)
	go func() { _, e := f.svc.ProcessDeskAI(ctx); done <- e }()
	select {
	case <-started:
	case e := <-done:
		t.Fatalf("first job ended %v", e)
	case <-time.After(10 * time.Second):
		t.Fatal("job not started")
	}
	send("second", "第二批")
	send("third", "补充说明")
	close(release)
	must(t, <-done)
	noticeCount(t, f, "SELECT count(*) FROM support_messages WHERE thread_id=$1 AND actor='desk/ai'", 1, th.ID)
	_, e := f.svc.ProcessDeskAI(ctx)
	must(t, e)
	noticeCount(t, f, "SELECT count(*) FROM support_messages WHERE thread_id=$1 AND actor='desk/ai'", 2, th.ID)
	noticeCount(t, f, "SELECT count(*) FROM desk_ai_jobs WHERE thread_id=$1", 0, th.ID)
	expect(t, calls.Load() == 2, "duplicate model call")
}
