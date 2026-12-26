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
