package control

import "testing"

func TestMemberTopics(t *testing.T) {
	seen := map[string]bool{}
	for _, group := range adminTopics {
		for _, k := range group.Kinds {
			if seen[k] || noticeCatalog[k].Audience != "user" {
				t.Fatal(k)
			}
			seen[k] = true
		}
	}
	for k, v := range noticeCatalog {
		if k != "system.test" && v.Audience == "user" && !seen[k] {
			t.Fatal(k)
		}
	}
}

func TestChatTopic(t *testing.T) {
	for _, group := range memberTopics {
		for _, kind := range group.Kinds {
			if kind == "support.reply" {
				t.Fatal("chat is not an optional member topic")
			}
		}
	}
	prefs := noticePreferences{Muted: []string{"support.reply", "order.paid"}, Disabled: []string{"push"}}
	prefs.normalizeTopics()
	if len(prefs.Muted) != 1 || prefs.Muted[0] != "order.paid" || len(prefs.Disabled) != 1 {
		t.Fatal(prefs)
	}
}

func TestSoundIndependence(t *testing.T) {
	off := false
	for _, kind := range []string{"support.reply", "desk.new", "desk.message", "desk.handoff", "desk.assignment", "system.test", "order.paid", "desk.timeout"} {
		var p noticePreferences
		if !p.audible(kind) {
			t.Fatalf("old profile muted %s", kind)
		}
		p.SupportSound = &off
		if p.audible(kind) == supportSoundKind(kind) {
			t.Fatalf("wrong support preference %s", kind)
		}
		p = noticePreferences{MessageSound: &off}
		if p.audible(kind) != supportSoundKind(kind) {
			t.Fatalf("wrong message preference %s", kind)
		}
	}
}
