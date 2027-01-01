package main

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"
)

type feedbackTestUI struct {
	routeTestUI
	label string
	ok    bool
}

func (v *feedbackTestUI) showFeedback(s string)  { v.label = s }
func (v *feedbackTestUI) copyText(s string) bool { return v.ok && s == "EXAMPLE" }

func TestCopyFeedbackReplacesAndExpires(t *testing.T) {
	v := &feedbackTestUI{ok: true}
	w := &window{ui: v, current: page{section: "invite", notice: "persistent error", rows: []item{{id: "copy:code", detail: "EXAMPLE"}}}}
	w.send("copy:code", nil)
	if !strings.Contains(v.label, tr(fcFeedbackCode)) || strings.Contains(v.label, "EXAMPLE") || v.replacements != 0 || w.pending {
		t.Fatal("clipboard feedback changed the page or revealed data")
	}
	old := w.feedback.until
	v.ok = false
	w.send("copy:code", nil)
	w.expireFeedback(old)
	if !strings.Contains(v.label, tr(fcFeedbackFailed)) || w.current.notice != "persistent error" {
		t.Fatal("expired earlier result cleared newer error")
	}
	w.expireFeedback(w.feedback.until)
	if v.label != "" {
		t.Fatal("failed copy did not expire")
	}
	v.ok = true
	w.send("copy:code", nil)
	w.show(page{section: "login"})
	if v.label != "" || w.feedback.text != "" {
		t.Fatal("session retained status")
	}
}

func TestArticleReturnAndVisibleAcknowledgment(t *testing.T) {
	var b desktopArticle
	if err := json.Unmarshal([]byte("{\"id\":\"story\",\"title\":\"Title\",\"body\":\"<b>Example</b>\",\"round\":3,\"revision\":7,\"runs\":[{\"text\":\"Example\",\"bold\":true}]}"), &b); err != nil {
		t.Fatal(err)
	}
	for from, to := range map[string]string{"store": "store", "home": "home", "noticeAnnouncements": "noticeAnnouncements", "inbox": "noticeBack", "noticePrompt": "home", "logout": "inbox"} {
		parent := articleParent(from, "")
		if parent != to || articleParent("noticeArticle", parent) != parent {
			t.Fatalf("%s returned to %s", from, parent)
		}
		a := &app{page: "noticeArticle"}
		a.status.Logged = true
		a.alerts.articleParent = parent
		p := a.displayArticle(&b, false)
		if p.shortcut.id != parent || (p.tab() == "store") != (from == "store") || p.rows[2].detail != "article" || p.rows[2].text != "Example" || !p.rows[2].runs[0].Bold {
			t.Fatal("article content/parent")
		}
		w := window{current: p, in: make(chan event, 2), ui: &routeTestUI{}}
		w.next = time.Now().Add(time.Minute)
		w.tick()
		if len(w.in) != 0 {
			t.Fatal("inactive article acknowledged")
		}
		w.focused = true
		w.tick()
		if len(w.in) != 1 || (<-w.in).action != "noticeOpened:story" || !w.passive || w.current.articleID != "" {
			t.Fatal("expected one foreground receipt")
		}
		if retry := a.displayArticle(&b, true); retry.articleID != "" || !slices.ContainsFunc(retry.rows, func(r item) bool { return r.id == "noticeArticle:story" }) {
			t.Fatal("failure must require manual retry")
		}
		b.Ends = 1
		expired, err := a.acknowledgeArticle(b.ID)
		if err != nil || expired.keep || expired.articleID != "" || a.alerts.awaiting != nil {
			t.Fatal("expired article retained an active acknowledgment")
		}
		b.Ends = 0
	}
}
