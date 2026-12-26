package main

import (
	"testing"
	"time"

	"fastcat.local/platform/api"
)

func TestChatPresenceFollowsFocusedPage(t *testing.T) {
	w := &window{ui: &routeTestUI{}, in: make(chan event, 2)}
	now := time.Now()
	w.show(page{section: "support", chat: api.ChatRead{Thread: "example", Seq: 21}})
	if w.chatPresence(now) {
		t.Fatal("unfocused view was marked read")
	}
	check := func(active string) {
		t.Helper()
		if !w.chatPresence(now) {
			t.Fatal("no presence update")
		}
		got := <-w.in
		if got.action != "@presence" || got.fields["thread"] != "example" || got.fields["visible"] != active || active == "true" && got.fields["seq"] != "21" || active == "false" && got.fields["seq"] != "" {
			t.Fatal(got)
		}
		w.pending = false
		if w.chatPresence(now.Add(time.Second)) {
			t.Fatal("heartbeat flood")
		}
	}
	w.focus(true)
	check("true")
	now = now.Add(16 * time.Second)
	check("true")
	w.focus(false)
	check("false")
	w.focus(true)
	check("true")
	w.show(page{section: "support"})
	check("false")
	w.show(page{section: "home"})
	if w.chatPresence(now) {
		t.Fatal("idle view sent presence")
	}
}
