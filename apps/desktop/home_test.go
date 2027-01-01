package main

import (
	"slices"
	"strings"
	"testing"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/client"
	"fastcat.local/platform/sdk/plantext"
)

func TestHomeTransportMenu(t *testing.T) {
	a := &app{page: "home"}
	a.status.Logged = true
	a.status.Remote.Features.Support = true
	for _, mode := range []string{"proxy", "adapter", "tun"} {
		a.restoreTransport(mode)
		p, err := a.home()
		if err != nil || p.title != tr("快猫") || p.shortcut.id != "inbox" || p.support.id != "support" {
			t.Fatal("home header", err)
		}
		for _, row := range p.rows {
			if row.id == "full-tunnel" || row.id == "adapter" || row.id == "home" {
				t.Fatalf("inline %s", row.id)
			}
		}
		if len(p.more) < 2 || p.more[0].id != "full-tunnel" || p.more[0].checked != (mode == "tun") ||
			p.more[0].locked || p.more[len(p.more)-1].id != "home" {
			t.Fatalf("%s: %+v", mode, p.more)
		}
		adapter := slices.IndexFunc(p.more, func(o homeOption) bool { return o.id == "adapter" })
		if (mode == "tun") != (adapter < 0) || (adapter >= 0 && p.more[adapter].checked != (mode == "adapter")) {
			t.Fatal(mode, p.more)
		}
		if a.transportMode() != mode {
			t.Fatal("rendering changed saved transport")
		}
	}
	a.restoreTransport("proxy")
	for _, lab := range []bool{false, true} {
		b := &app{page: "home", status: a.status, lab: lab}
		b.status.Connected, b.status.Proxy = true, "127.0.0.1:8000"
		options := b.homeOptions()
		p := slices.IndexFunc(options, func(o homeOption) bool { return o.id == "copy:proxy" })
		if p < 0 || options[p].hint != b.status.Proxy || b.canChangeTransport("copy:proxy") || b.canChangeTransport("home") {
			t.Fatal("local proxy action", lab, options)
		}
	}
	for _, test := range []string{"connected", "recovering", "restore", "lab", "logged-out", "stale-page"} {
		b := &app{page: "home", status: a.status}
		switch test {
		case "connected":
			b.status.Connected = true
		case "recovering":
			b.status.Recovering = true
		case "restore":
			b.restoreAt = time.Now().Add(time.Minute)
		case "lab":
			b.lab = true
		case "logged-out":
			b.status.Logged = false
		case "stale-page":
			b.page = "profile"
		}
		before := b.restoreAt
		for _, id := range []string{"full-tunnel", "adapter"} {
			if test != "stale-page" && b.canChangeTransport(id) {
				t.Fatal("unlocked", test, id)
			}
			p, err := b.handle(event{action: id})
			if err != nil || !p.keep || b.restoreAt != before || b.transportMode() != "proxy" {
				t.Fatalf("%s %s changed transport or canceled restore: %v", test, id, err)
			}
		}
	}
}

func TestHomeCarouselPreservesViewAndPendingAction(t *testing.T) {
	a, w, v := tabFixture()
	a.overview.Account = api.Account{Plan: "p", Quota: 1024, Expires: time.Now().Unix() + 86400*30}
	a.alerts.cards = []desktopAnnouncement{{ID: "one", Title: "A"}, {ID: "two", Title: "B", Pinned: true, Seen: 1}}
	a.alerts.previews = map[string]homePreview{"one": {id: "one", text: "1"}, "two": {id: "two", text: "2"}}
	initial := a.rootPage("home")
	a.prepareRoots(&initial)
	w.show(initial)
	before, deadline := v.replacements, w.next
	w.changeSlide = time.Now().Add(-time.Second)
	w.focused = false
	w.tick()
	if w.pending {
		t.Fatal("hidden window rotated")
	}
	w.focused = true
	w.tick()
	if !w.passive || v.busy || len(w.in) != 1 {
		t.Fatal("slide did not run as a passive update")
	}
	ev := <-w.in
	if ev.action != "noticeRotate:next" {
		t.Fatal(ev)
	}
	w.send("lines", nil)
	update, err := a.handle(ev)
	if err != nil || !update.keep || update.slide == nil || update.slide.text() != "2" {
		t.Fatalf("rotation: %v %+v", err, update.slide)
	}
	w.out <- update
	w.tick()
	cached, ok := w.current.cachedRoot("home")
	if !ok || w.current.slide.index != 1 || cached.slide.index != 1 || w.current.rows[1].id != "noticeArticle:two" ||
		strings.Contains(w.current.rows[0].text, "NEW") || cached.rows[2].text != "2/2 ›" ||
		v.replacements != before || w.next != deadline || a.alerts.awaiting != nil || w.current.articleID != "" {
		t.Fatal("rotating a card affected the screen, refresh deadline or read state")
	}
	if len(w.in) != 1 || (<-w.in).action != "lines" {
		t.Fatal("rotation dropped a click")
	}
	manual, err := a.handle(event{action: "noticeRotate:0"})
	if err != nil || manual.slide == nil || manual.slide.index != 0 {
		t.Fatal("direct page selection failed", err)
	}
}

func TestHomeExpiredCardDropsPageIndicator(t *testing.T) {
	a, w, v := tabFixture()
	a.overview.Account = api.Account{Plan: "p", Quota: 1024, Expires: time.Now().Unix() + 86400*30}
	a.alerts.cards = []desktopAnnouncement{{ID: "one", Title: "A"}, {ID: "two", Title: "B"}}
	initial := a.rootPage("home")
	a.prepareRoots(&initial)
	w.show(initial)
	before := v.replacements
	a.alerts.cards[0].Ends = time.Now().Unix() - 1
	update, err := a.rotateHome("next")
	if err != nil || update.slide == nil || update.slide.count != 1 {
		t.Fatal("expected one live card", err)
	}
	w.updateSlide(update.slide)
	cached, ok := w.current.cachedRoot("home")
	if !ok || cached.slide.count != 1 || w.current.slide.article.ID != "two" || !w.changeSlide.IsZero() || v.replacements != before+1 {
		t.Fatal("an expired page is still shown or scheduled")
	}
	w.updateSlide(update.slide)
	if v.replacements != before+1 {
		t.Fatal("preview rebuilt unchanged controls")
	}
}

func TestHomePreviewRequiresMatchingArticle(t *testing.T) {
	c := desktopAnnouncement{ID: "1", Round: 2, Revision: 3, Body: "<b>raw</b>"}
	p := homePreview{id: "1", round: 2, revision: 3, english: useEnglish.Load()}
	b := desktopArticle{desktopAnnouncement: c, Runs: []plantext.Run{{Text: "  line\n"}, {Text: " 2 "}}}
	b.Revision++
	p.load(b)
	if p.text != "" {
		t.Fatal("stale excerpt")
	}
	b.Revision = c.Revision
	p.load(b)
	if p.text != "line 2" || strings.Contains(p.text, "<") {
		t.Fatal(p.text)
	}
	changed := c
	changed.Round++
	if p.matches(changed) {
		t.Fatal("a new round reused content")
	}
}

func TestHomeLatencyIsScopedToCurrentDirectory(t *testing.T) {
	a := &app{page: "home", selected: "one"}
	a.status.Logged = true
	a.overview.Network = api.Network{Version: "v1", Lines: []api.Line{{ID: "one", Name: "SG"}}}
	a.homeSamples = homeLatency{"v1", map[string]client.Latency{"one": {Status: "ok", Millis: 42}}}
	if delay := a.rootModel().homeDelay(); delay != "42 ms" {
		t.Fatal(delay)
	}
	a.overview.Network.Version = "v2"
	if a.homeDelay() != "" {
		t.Fatal("stale latency after a route change")
	}
	a.overview.Network.Version = "v1"
	a.overview.Network.Lines = nil
	if a.homeDelay() != "" {
		t.Fatal("removed line should have no latency")
	}
}
