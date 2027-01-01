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

func TestMemberChatOmitsRatingsAndQuickQuestions(t *testing.T) {
	a := &app{page: "support"}
	for _, state := range []string{"new", "ai", "closed"} {
		thread := api.Thread{ID: "test", Round: 3, State: state, Closed: state == "closed", CanRate: true}
		page := a.renderChat(api.ChatPage{Thread: thread}, 0)
		for _, id := range []string{"rate-chat:3", "query-plan", "query-data", "query-orders"} {
			if hasChatAction(page, id) {
				t.Fatalf("%s exposed %s", state, id)
			}
		}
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
		_, err := a.handle(event{action: "chat-human", fields: draft})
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

func TestMemberChatPreviewIsReadOnly(t *testing.T) {
	a := &app{page: "home"}
	a.status.Logged = true
	a.status.Remote.Features.Support = true
	th := api.Thread{ID: "t", Round: 4, Owner: "A", OwnerAvatar: []byte("avatar"), Assigned: true, RefreshID: "private", State: "human", Unread: 1}
	batch := api.ChatPage{Thread: th, Messages: []api.ChatMessage{
		{Seq: 5, Source: "human", Staff: true, Round: 4, Name: "A", Text: "one"},
		{Seq: 8, Source: "human", Staff: true, Round: 4, Name: "A", Text: "two", At: 601},
		{Seq: 9, Source: "user", Round: 4, Text: "three", At: 602},
	}}
	p := a.previewChat(localConversation{ChatPage: batch, Draft: &localDraft{Thread: "t", Round: 4, Text: "unsent"}})
	if a.page != "home" || a.chatSnapshot.ID != "" || a.visibleSeq != 0 || !p.chatPreview || p.chat.Seq != 0 || hasChatAction(p, "send") || !hasChatAction(p, "chat-photo") {
		t.Fatal("preview invoked live behavior")
	}
	var tails, labels, avatars int
	for _, r := range p.rows {
		if r.kind == "image" && r.detail == "speaker" {
			avatars++
		}
		if r.kind == "note" && r.text == "A" {
			labels++
		}
		if r.bubbleTail {
			tails++
		}
		if strings.HasPrefix(r.id, "consent:") || r.id == "text" && r.detail != "unsent" {
			t.Fatal("stale action or lost draft")
		}
	}
	if tails != 2 || labels != 1 || avatars != 1 {
		t.Fatal("presentation", tails, labels, avatars)
	}
	w := &window{ui: &routeTestUI{}, out: make(chan page, 1), in: make(chan event, 2), pending: true, focused: true}
	w.out <- p
	if !w.tick() || !w.pending || !w.current.chatPreview || w.chatPresence(time.Now()) {
		t.Fatal("premature read")
	}
	a.page = "support"
	w.out <- a.renderChat(batch, 0)
	if !w.tick() || !w.current.relabel || w.current.chatPreview || w.current.chat.Seq != 9 {
		t.Fatal("lost live page or edits")
	}
	th.OwnerAvatar = []byte("changed")
	if !chatChanged(batch.Thread, th) {
		t.Fatal("owner photo not refreshed")
	}
	th.Round++
	w.show(a.renderChat(api.ChatPage{Thread: th}, 0))
	if w.current.relabel {
		t.Fatal("draft crossed rounds")
	}
}

func TestChatConsentIsRequestedOnly(t *testing.T) {
	a := &app{page: "support"}
	a.status.Logged = true
	thread := api.Thread{ID: "test", Round: 1, State: "human", Member: true, Assigned: true, OwnerID: "seat"}
	batch := api.ChatPage{Thread: thread}
	p := a.renderChat(batch, 0)
	if p.promptAction != "" || hasChatAction(p, "consent:diagnose:seat:300") || hasChatAction(p, "consent:refresh:seat:300") {
		t.Fatal("unsolicited permission")
	}
	batch.Assistance, batch.AssistanceSeq = "diagnose", 9
	p = a.renderChat(batch, 0)
	if p.promptAction != "consent:diagnose:seat:300" || p.promptSeq != 9 {
		t.Fatal("missing passive request")
	}
	batch.Thread.DiagnoseUntil = time.Now().Unix() + 300
	p = a.renderChat(batch, 0)
	if p.promptAction != "" || !hasChatAction(p, "consent:diagnose:seat:0") {
		t.Fatal("expected revoke only")
	}
}

func TestVisitorSupportHasNoMemberControls(t *testing.T) {
	a := &app{}
	if p := a.login(false); p.support.id != "" {
		t.Fatal("disabled support exposed")
	}
	a.status.Remote.Features.Support = true
	if p := a.login(false); p.support.id != "support" || len(p.tabs) > 0 {
		t.Fatal("missing guest entry")
	}
	a.page = "support"
	batch := api.ChatPage{Thread: api.Thread{ID: "test", Round: 1, Assigned: true, OwnerID: "seat", State: "human", Unread: 3, Member: true}, Assistance: "diagnose", AssistanceSeq: 4}
	p := a.renderChat(batch, 0)
	if p.shortcut.id != "login" || p.promptAction != "" || a.unread != 0 {
		t.Fatal("member state leaked into visitor chat")
	}
	if _, err := a.handle(event{action: "consent:diagnose:seat:300"}); err == nil {
		t.Fatal("guest could grant access")
	}
	a.login(false)
	if a.activeChat() || a.chatSnapshot.ID != "" {
		t.Fatal("stale visitor thread")
	}
}

func TestRemoteAssistanceOnlyLive(t *testing.T) {
	a := &app{page: "support"}
	a.status.Logged = true
	th := api.Thread{ID: "test", Round: 1, State: "ai", Member: true, AssistRevision: 1}
	b := api.ChatPage{Thread: th, Messages: []api.ChatMessage{{Seq: 32, Name: "n", Text: "request"}}, Remote: &api.AssistState{Grants: []api.AssistGrant{{ID: "key", Seq: 32, State: "pending", Current: true}}}}
	if p := a.renderChat(b, 0); p.promptAction != "assist-view:key" || p.promptSeq != 32 {
		t.Fatalf("no live request: %s", p.promptAction)
	}
	if p := a.renderChat(b, 32); p.promptAction != "" {
		t.Fatal("history triggered request")
	}
	b.Remote.Grants[0].State = "later"
	if p := a.renderChat(b, 0); p.promptAction != "" {
		t.Fatal("deferred prompt reopened")
	}
	b.Remote.Grants[0].State = "pending"
	b.Remote.Grants[0].Seq = 33
	if p := a.renderChat(b, 0); p.promptAction != "" {
		t.Fatal("prompt before explanation")
	}
	b.Remote.Grants[0].Seq = 32
	b.Remote.Grants[0].Current = false
	if p := a.renderChat(b, 0); p.promptAction != "" {
		t.Fatal("another device prompt")
	}
	next := th
	next.AssistRevision++
	if !chatChanged(th, next) {
		t.Fatal("missed assistance-only event")
	}
}

func TestRemoteAssistanceRefreshAndLatePrompt(t *testing.T) {
	a := &app{page: "support", chatSnapshot: api.Thread{ID: "session", Member: true, Round: 1}}
	a.status.Logged = true
	a.status.Remote.Features.Support = true
	if !a.mayOpenAssistance("pending") || !a.mayOpenAssistance("") {
		t.Fatal("live request blocked")
	}
	a.before = 42
	if a.mayOpenAssistance("pending") {
		t.Fatal("prompt during history navigation")
	}
	a.before = 0
	a.page = "assist"
	if !a.mayOpenAssistance("") || a.mayOpenAssistance("pending") {
		t.Fatal("manual refresh or stale scheduled request")
	}
	a.chatSnapshot.Closed = true
	if a.mayOpenAssistance("") {
		t.Fatal("closed chat")
	}
	a.chatSnapshot.Closed = false
	a.status.Logged = false
	if a.mayOpenAssistance("") {
		t.Fatal("logged out")
	}
	a.status.Logged = true
	a.status.Remote.Features.Support = false
	if a.mayOpenAssistance("") {
		t.Fatal("support disabled")
	}
}
