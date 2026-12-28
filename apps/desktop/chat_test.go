package main

import (
	"strings"
	"testing"
	"time"

	"fastcat.local/platform/api"
)

func hasChatAction(p page, action string) bool {
	for _, r := range p.rows {
		if r.id == action {
			return true
		}
	}
	return false
}

func TestChatRatingIsBoundToClosedRound(t *testing.T) {
	a := &app{page: "support"}
	th := api.Thread{ID: "test", Round: 3, State: "closed", Closed: true, CanRate: true}
	if !hasChatAction(a.renderChat(api.ChatPage{Thread: th}, 0), "rate-chat:3") {
		t.Fatal("eligible closed chat was not rateable")
	}
	if _, err := a.rateChat("3", "6"); err == nil {
		t.Fatal("out of range score accepted")
	}
	rated := th
	rated.CanRate, rated.Rating = false, 5
	if !chatChanged(th, rated) || hasChatAction(a.renderChat(api.ChatPage{Thread: rated}, 0), "rate-chat:3") {
		t.Fatal("rating wasn't reflected after refresh")
	}
}

func TestChatStateAndSource(t *testing.T) {
	a := &app{page: "support"}
	a.status.Logged = true
	a.status.Remote.Features.Support = true
	th := api.Thread{ID: "live", Round: 1}
	for _, v := range []struct {
		state, label string
		allowed      bool
	}{
		{"new", "发送消息开始咨询", true},
		{"ai", "AI 助手接待中", true},
		{"waiting", "等待客服接入", false},
		{"human", "Alex", false},
		{"closed", "会话已结束，可以发消息重新咨询", false},
	} {
		th.State = v.state
		th.Assigned = v.state == "human"
		th.Owner = yn(th.Assigned, "Alex", "")
		th.Closed = v.state == "closed"
		p := a.renderChat(api.ChatPage{Thread: th}, 0)
		if p.rows[0].text != v.label || hasChatAction(p, "chat-human") != v.allowed {
			t.Fatalf("state %s: %+v", v.state, p.rows[0])
		}
	}
	for source, want := range map[string]string{"ai": "AI 助手", "system": "系统", "user": "我", "human": "Alex", "": "Alex"} {
		got := chatSender(api.ChatMessage{Source: source, Name: "Alex", Staff: source != "user"})
		if got != want {
			t.Fatalf("source %s: %s", source, got)
		}
	}
	old := api.Thread{ID: "live", Round: 1, State: "ai", Latest: 23}
	if chatChanged(old, old) {
		t.Fatal("unchanged chat forced a redraw")
	}
	next := old
	next.PeerSeen++
	if !chatChanged(old, next) {
		t.Fatal("read receipt ignored")
	}
	next = old
	next.Unread++
	if !chatChanged(old, next) {
		t.Fatal("same-second answer ignored")
	}
	next = old
	next.State = "waiting"
	if !chatChanged(old, next) {
		t.Fatal("state-only change ignored")
	}
}

func TestChatHandoffRetry(t *testing.T) {
	a := &app{page: "support"}
	a.status.Logged = true
	a.status.Remote.Features.Support = true
	batch := api.ChatPage{Thread: api.Thread{ID: "chat", Round: 2, State: "ai", Latest: 1000}, Messages: []api.ChatMessage{{Seq: 9001}}}
	view := a.renderChat(batch, 0)
	if view.chat.Seq != 9001 || a.visibleSeq != 9001 {
		t.Fatal("timestamp used instead of visible message sequence")
	}
	draft := map[string]string{"text": "draft", "file": "unavailable"}
	attempt := func() {
		t.Helper()
		_, err := a.handle(event{"chat-human", draft})
		if err == nil || err.Error() != "configuration" || a.humanKey == "" {
			t.Fatal("offline handoff lost retry key")
		}
	}
	attempt()
	key := a.humanKey
	if !a.renderChat(batch, 0).relabel {
		t.Fatal("refresh would lose fields")
	}
	attempt()
	if key != a.humanKey || draft["text"] != "draft" || draft["file"] != "unavailable" {
		t.Fatal("request changed draft or retry key")
	}
	batch.Thread.Round++
	a.renderChat(batch, 0)
	if a.humanKey != "" {
		t.Fatal("retry key crossed rounds")
	}
	if p := a.renderChat(batch, 99); hasChatAction(p, "chat-human") || p.chat.Thread != "" {
		t.Fatal("history sent presence or accepted a handoff")
	}
	a.reset()
	if a.chatSnapshot.ID != "" || a.humanKey != "" || a.visibleSeq != 0 {
		t.Fatal("chat persisted across accounts")
	}
}

func TestChatRefreshPreservesQueuedSend(t *testing.T) {
	w := &window{ui: &routeTestUI{}, in: make(chan event, 2), out: make(chan page, 1), pending: true}
	p := page{section: "support", chat: api.ChatRead{Thread: "thread"}, chatRound: 1, relabel: true}
	p.field("消息", "text")
	p.primary("发送", "send")
	w.show(p)
	if w.current.relabel {
		t.Fatal("other page fields copied to chat")
	}
	w.send("send", map[string]string{"text": "draft"})
	w.out <- p
	if !w.tick() || len(w.in) != 1 || !w.current.relabel {
		t.Fatal("lost send during sync")
	}
	if ev := <-w.in; ev.action != "send" || ev.fields["text"] != "draft" {
		t.Fatal("wrong pending action")
	}
	w.send("send", map[string]string{"text": "previous round"})
	p.chatRound++
	w.out <- p
	if !w.tick() || len(w.in) != 0 {
		t.Fatal("stale draft sent after reopen")
	}
}

func TestChatNotificationRoute(t *testing.T) {
	a := &app{}
	m := deskMessage{Kind: "support.reply", Destination: "support"}
	if a.supportNotice(m) {
		t.Fatal("disabled chat opened")
	}
	a.status.Remote.Features.Support = true
	if !a.supportNotice(m) {
		t.Fatal("missing chat target")
	}
	m.Destination = "https://example.invalid"
	if a.supportNotice(m) {
		t.Fatal("untrusted target")
	}
	w := &window{ui: &routeTestUI{}, current: page{tabs: []item{{id: "home"}}}, in: make(chan event, 1), next: time.Now().Add(time.Minute), alertID: 7}
	w.followAlert()
	if len(w.in) != 1 || (<-w.in).action != "noticeAlert:7" {
		t.Fatal("notification not resolved from inbox")
	}
	w.pending = false
	w.current.field("消息", "text")
	w.followAlert()
	if len(w.in) != 0 {
		t.Fatal("alert replaced a draft")
	}
	w.show(page{section: "login"})
	if w.alertID != 0 {
		t.Fatal("alert crossed accounts")
	}
	if strings.Contains(chatSender(api.ChatMessage{Source: "system", Name: "example"}), "example") {
		t.Fatal("system name spoofing")
	}
}

func TestChatQueryDraft(t *testing.T) {
	for _, q := range chatQueries() {
		for _, fields := range []map[string]string{{"text": "未发送"}, {"file": "draft.png"}} {
			if text, ok := queryDraft(q.id, fields); !ok || text != "" {
				t.Fatal("overwrote draft")
			}
		}
		if text, ok := queryDraft(q.id, nil); !ok || text == "" || text != q.label {
			t.Fatal("query not filled")
		}
	}
	if _, ok := queryDraft("send", nil); ok {
		t.Fatal("intercepted send")
	}
}

func TestChatReadingOrderAndComposer(t *testing.T) {
	a := &app{page: "support"}
	p := a.renderChat(api.ChatPage{Thread: api.Thread{ID: "conversation", Round: 1}, Messages: []api.ChatMessage{
		{Text: "question", Source: "user", Seq: 7}, {Text: "answer", Staff: true, Source: "human", Seq: 8},
	}}, 0)
	var order []string
	for _, row := range p.rows {
		if row.kind == "label" {
			order = append(order, row.detail+":"+row.text)
		}
		if row.id == "text" || row.id == "send" {
			order = append(order, row.id)
		}
	}
	if strings.Join(order, ",") != "outgoing:question,incoming:answer,text,send" {
		t.Fatal(order)
	}
}
