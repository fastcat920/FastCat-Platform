package control_test

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"strings"
	"testing"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/terminal"
)

type localKey struct{ signer }

func (k localKey) PublicDER() []byte           { v, _ := k.PublicKey(); return v }
func (k localKey) SignMessage(b []byte) []byte { v, _ := k.Sign(b); return v }

func (f *fixture) openTerminal(t *testing.T, desk bool, k localKey, s string) *terminal.Engine {
	t.Helper()
	cfg, _ := json.Marshal(map[string]any{"name": "Fixture", "root": f.server.Certificate().Raw, "base": f.server.URL, "desk": desk})
	e, err := terminal.New(string(cfg), k, s)
	must(t, err)
	t.Cleanup(e.Close)
	return e
}

func callTerminal(t *testing.T, eng *terminal.Engine, op string, input, output any) {
	t.Helper()
	b := "{}"
	if input != nil {
		p, e := json.Marshal(input)
		must(t, e)
		b = string(p)
	}
	raw := eng.Invoke(op, b)
	if strings.Contains(raw, `"error":`) {
		t.Fatalf("op %s: %.80s", op, raw)
	}
	if output != nil {
		must(t, json.Unmarshal([]byte(raw), output))
	}
}

func TestTerminalSupport(t *testing.T) {
	f := newFixture(t, time.Minute)
	f.publish(t, "127.0.0.1:5532")
	f.staffAccount(t, "seat", "support")
	priv := localKey{f.device(t).Key.(signer)}
	customer := f.openTerminal(t, false, localKey{f.device(t).Key.(signer)}, "")
	seat := f.openTerminal(t, true, priv, "")
	callTerminal(t, seat, "login", api.Login{Email: "seat@example.invalid", Password: "Dedicated-test-only-seat"}, nil)
	callTerminal(t, customer, "login", api.Login{Email: mail, Password: pass}, nil)
	for _, e := range []*terminal.Engine{f.openTerminal(t, false, priv, seat.SavedSession()), f.openTerminal(t, true, priv, customer.SavedSession())} {
		expect(t, e.SavedSession() == "", "operator credentials reused")
	}
	seat = f.openTerminal(t, true, priv, seat.SavedSession())
	expect(t, strings.Contains(seat.Invoke("account", ""), "invalid_input") && strings.Contains(customer.Invoke("queue", ""), "invalid_input"), "wrong endpoint")
	var ch api.Thread
	callTerminal(t, customer, "supportOpen", nil, &ch)
	img := image.NewRGBA(image.Rect(0, 0, 180, 180))
	copy(img.Pix, secureRandom(len(img.Pix)))
	var pic bytes.Buffer
	must(t, png.Encode(&pic, img))
	expect(t, pic.Len() > 65536, "image too small for bridge test")
	post := api.ChatPost{Thread: ch.ID, Key: "png", Text: "线路", Image: pic.Bytes()}
	var msg api.ChatMessage
	callTerminal(t, customer, "supportSend", post, &msg)
	var queue []api.Thread
	callTerminal(t, seat, "queue", nil, &queue)
	expect(t, len(queue) == 1 && queue[0].ID == ch.ID && msg.File != "", "queue or attachment")
	target := map[string]string{"id": ch.ID}
	callTerminal(t, seat, "claim", target, nil)
	var photo api.ChatPhoto
	callTerminal(t, seat, "supportImage", map[string]string{"id": msg.File}, &photo)
	expect(t, len(photo.Image) > 65536, "photo lost")
	callTerminal(t, customer, "supportStatus", nil, &ch)
	allow := api.Consent{Thread: ch.ID, Owner: ch.OwnerID, Seconds: 60, Scope: "refresh"}
	callTerminal(t, customer, "supportConsent", allow, nil)
	callTerminal(t, seat, "refresh", target, nil)
	callTerminal(t, customer, "supportStatus", nil, &ch)
	request := map[string]string{"id": ch.RefreshID}
	var data json.RawMessage
	callTerminal(t, customer, "supportAssist", request, &data)
	expect(t, bytes.Contains(data, []byte("香港直连")) && !bytes.Contains(data, []byte("127.0.0.1")), "leaked network address")
	again, _ := json.Marshal(request)
	expect(t, strings.Contains(customer.Invoke("supportAssist", string(again)), "forbidden"), "second refresh was accepted")
	callTerminal(t, seat, "close", target, nil)
	callTerminal(t, seat, "logout", nil, nil)
	expect(t, seat.SavedSession() == "", "seat remained logged in")
}

func TestTerminalDeskWorkspace(t *testing.T) {
	ctx := t.Context()
	type M = map[string]any
	f := newFixture(t, time.Minute)
	f.publish(t, "127.0.0.1:5532")
	_, who := f.staffAccount(t, "operator", "support")
	member := f.openTerminal(t, false, localKey{f.device(t).Key.(signer)}, "")
	seat := f.openTerminal(t, true, localKey{f.device(t).Key.(signer)}, "")
	callTerminal(t, member, "login", api.Login{Email: mail, Password: pass}, nil)
	call := func(op string, input, output any) {
		t.Helper()
		callTerminal(t, seat, op, input, output)
	}
	call("login", api.Login{Email: "operator@example.invalid", Password: "Dedicated-test-only-operator"}, nil)
	var th api.Thread
	callTerminal(t, member, "supportOpen", nil, &th)
	send := func(key, text string) {
		t.Helper()
		callTerminal(t, member, "supportSend", api.ChatPost{Thread: th.ID, Key: key, Text: text}, nil)
	}
	id := M{"id": th.ID}
	raw, err := json.Marshal(id)
	must(t, err)
	expect(t, strings.Contains(member.Invoke("deskQueue", "{}"), "invalid_input"), "member reached staff search")
	expect(t, strings.Contains(seat.Invoke("deskPreview", `{"id":"../staff"}`), "invalid_input"), "unchecked path")
	send("old", "上次咨询")
	var queue testDeskQueue
	call("deskQueue", M{"view": "waiting", "q": th.ID, "limit": 1, "offset": 0}, &queue)
	expect(t, queue.Total == 1 && queue.Counts["unread"] == 1 && len(queue.Items) == 1 && queue.Items[0].ID == th.ID, "unexpected queue")
	var preview api.ChatPage
	call("deskPreview", id, &preview)
	expect(t, !preview.Thread.Assigned && len(preview.Messages) == 1, "preview claimed or lost the chat")
	call("deskQueue", M{"view": "unread"}, &queue)
	expect(t, queue.Total == 1 && queue.Counts["waiting"] == 1, "preview changed unread or dispatch state")
	expect(t, strings.Contains(seat.Invoke("deskContext", string(raw)), "forbidden"), "unclaimed context")
	call("claim", id, nil)
	call("close", id, nil)
	send("current", "如何切换节点")
	call("claim", id, nil)
	var customer struct {
		Member  bool
		Round   int64
		Profile struct{ Email string }
	}
	call("deskContext", id, &customer)
	expect(t, customer.Member && customer.Round == 2 && strings.Contains(customer.Profile.Email, "***"), "unexpected member profile")
	var history struct {
		Round    int64
		Messages []api.ChatMessage
	}
	call("deskHistory", M{"id": th.ID, "round": 1, "before": 0}, &history)
	expect(t, history.Round == 1 && len(history.Messages) == 1 && history.Messages[0].Text == "上次咨询", "wrong archived messages")
	var note struct{ Text string }
	call("deskSummary", id, &note)
	expect(t, strings.Contains(note.Text, "如何切换节点") && !strings.Contains(note.Text, "上次咨询"), "wrong summary scope")

	agent := enableWorkerModel(t, f)
	f.svc.AssistantTransport = aiHTTP(func(*http.Request) (*http.Response, error) { return workerReply() })
	var options []api.AIRecord
	call("aiOptions", nil, &options)
	expect(t, len(options) == 1 && options[0].ID == agent && options[0].Revision > 0, "agent missing")
	var knowledge struct{ Collections []api.KnowledgeCollection }
	call("aiKnowledge", nil, &knowledge)
	expect(t, len(knowledge.Collections) == 1, "missing collection")
	var hits []api.KnowledgeMatch
	call("aiRetrieve", M{"question": "切换节点", "collection": knowledge.Collections[0].ID, "limit": 6, "mode": "configured"}, &hits)
	expect(t, len(hits) == 1 && hits[0].Body == deskWorkerAnswer, "retrieval mismatch")
	var doc api.KnowledgeDocument
	call("aiDocument", M{"id": hits[0].Document}, &doc)
	expect(t, doc.Body == hits[0].Body, "document mismatch")
	var draft api.AIAnswer
	call("aiDraft", M{"agent": agent, "revision": options[0].Revision, "thread": th.ID, "question": "如何切换节点"}, &draft)
	expect(t, draft.Text == deskWorkerAnswer && len(draft.Sources) == 1, "draft did not use the configured agent")
	noticeCount(t, f, "SELECT count(*) FROM support_messages WHERE thread_id=$1 AND from_staff", 0, th.ID)
	expect(t, strings.Contains(seat.Invoke("deskHandback", string(raw)), "conflict"), "unanswered handback accepted")
	reply := api.Article{ID: "help", Kind: "reply", Body: "请在首页选择节点", Category: "连接", Published: true}
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/support/replies", reply, &reply))
	var categories []string
	call("replyCategories", nil, &categories)
	expect(t, len(categories) == 1 && categories[0] == reply.Category, "missing category")
	var page struct{ Items []api.Article }
	call("snippets", M{"offset": 0, "conditions": []M{{"field": "category", "op": "=", "value": reply.Category}, {"field": "query", "op": "contains", "value": "选择节点"}}}, &page)
	expect(t, len(page.Items) == 1 && page.Items[0].ID == reply.ID, "snippet filtering")
	post := M{"thread": th.ID, "key": "answer", "text": reply.Body, "reply": reply.ID, "reply_revision": page.Items[0].Revision, "round": history.Round}
	stale, err := json.Marshal(post)
	must(t, err)
	expect(t, strings.Contains(seat.Invoke("supportSend", string(stale)), "conflict"), "archived draft sent to a new round")
	post["round"] = customer.Round
	call("supportSend", post, nil)
	noticeCount(t, f, "SELECT count(*) FROM support_reply_usage WHERE article_id=$1 AND uses=1", 1, reply.ID)
	call("deskHandback", id, nil)
	call("deskQueue", M{"view": "ai"}, &queue)
	expect(t, queue.Total == 1 && queue.Items[0].ID == th.ID, "chat not handed back")
	send("human", "转人工")
	call("claim", id, nil)
	other, target := f.staffAccount(t, "backup", "support")
	must(t, other.Do(ctx, "POST", "/v1/admin/support/duty", M{"mode": "on", "capacity": 1}, nil))
	var targets []struct{ ID string }
	call("deskTargets", nil, &targets)
	expect(t, len(targets) == 1 && targets[0].ID == target.ID, "missing transfer target")
	call("deskTransfer", M{"id": th.ID, "owner": who.ID, "target": target.ID}, nil)
	noticeCount(t, f, "SELECT count(*) FROM support_threads WHERE id=$1 AND assigned=$2", 1, th.ID, target.ID)
	expect(t, strings.Contains(seat.Invoke("deskContext", string(raw)), "forbidden"), "former owner retained context")
}
