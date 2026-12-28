package main

import (
	"slices"
	"strings"
	"testing"
)

func TestAnnouncementBannerSurfaces(t *testing.T) {
	a := &app{}
	a.alerts.banner = desktopAnnouncement{ID: "home-id", Level: "maintenance", Title: "A\nB"}
	a.alerts.storeBanner = desktopAnnouncement{ID: "offer", Level: "marketing", Title: "C"}
	for _, tc := range []struct{ surface, id, title string }{{"home", "home-id", "A B"}, {"store", "offer", "C"}} {
		a.page = tc.surface
		var p page
		a.announcementBanner(&p)
		if len(p.rows) != 2 || p.rows[0].id != "noticeArticle:"+tc.id || p.rows[1].id != "noticeDismiss:"+tc.id ||
			p.rows[0].detail != "banner-title" || p.rows[1].detail != "banner-close" || !strings.HasSuffix(p.rows[0].text, tc.title) {
			t.Fatalf("wrong banner controls on %s: %+v", tc.surface, p.rows)
		}
	}
	a.alerts.storeBanner.Ends = 1
	var p page
	a.announcementBanner(&p)
	if len(p.rows) != 0 {
		t.Fatal("expired offer was displayed")
	}
}

func TestNotificationNavigation(t *testing.T) {
	a := &app{}
	if a.noticeTarget("support") != "" || a.noticeTarget("https://example.invalid") != "" || a.noticeTarget("logout") != "" || a.noticeTarget("gifts") != "giftHistory" {
		t.Fatal("unsafe target")
	}
	a.status.Remote.Features.Support = true
	if a.noticeTarget("support") != "support" {
		t.Fatal("support")
	}
	w := &window{current: page{tabs: []item{{id: "home"}}}, in: make(chan event, 1)}
	w.current.field("", "draft")
	w.followAlert()
	if w.pending {
		t.Fatal("replaced a draft")
	}
	for _, v := range []string{"25:00", "23:60", "25:1", "no"} {
		if _, err := noticeMinute(v, 0); err == nil {
			t.Fatal(v)
		}
	}
	if v, err := noticeMinute("09:08", 0); err != nil || v != 548 {
		t.Fatal("time")
	}
	var p noticeProfile
	p.Prefs.Muted = []string{"desk.timeout", "marketing.coupon"}
	o := noticeOptions[len(noticeOptions)-1]
	o.toggle(&p)
	if o.on(&p) || len(p.Prefs.Muted) != len(o.values)+1 {
		t.Fatal("not muted")
	}
	o.toggle(&p)
	if !slices.Equal(p.Prefs.Muted, []string{"desk.timeout"}) {
		t.Fatal("other prefs")
	}
}

func TestRootUnreadAndModeOrder(t *testing.T) {
	a := &app{page: "home", lab: true}
	a.status.Logged = true
	a.status.Remote.Features.Support = true
	a.alerts.tabs = noticeTabs{Store: 2, Invite: 3, Profile: 4}
	a.alerts.unread = 12
	a.overview.Marketing.Unread = 1
	a.unread = 5
	p, err := a.home()
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]int{"home": 4, "inbox": 13, "profile": 9, "support": 5, "store": 2, "invite": 3} {
		if got := p.badges.count(id); got != want {
			t.Fatalf("%s unread=%d want %d", id, got, want)
		}
	}
	index := slices.IndexFunc(p.rows, func(r item) bool { return r.id == "lines" })
	if index < 2 || p.rows[index-2].id != "routing-mode:rule" || p.rows[index-1].id != "routing-mode:global" || p.rows[index].detail != "" {
		t.Fatal("mode must precede routes")
	}
	if p.rows[index-2].kind != "primary" || p.rows[index-1].kind != "button" || !strings.Contains(p.rows[index].text, tr(fcAuto)) {
		t.Fatal("home should show rule mode and automatic selection separately")
	}
	a.status.RouteMode, a.status.Connected, a.status.Name = "global", true, "SG-1"
	connected, err := a.home()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range connected.rows {
		if r.id == "routing-mode:global" && r.kind != "primary" || r.id == "lines" && !strings.Contains(r.text, "SG-1") {
			t.Fatal("home should show global mode and connected node separately")
		}
	}
	a.alerts.unified = true
	a.status.Remote.Features.Support = false
	b := a.badgeCounts()
	if b.count("home") != 3 || b.count("inbox") != 12 || b.count("profile") != 4 || b.chat != 0 {
		t.Fatal(b)
	}
	a.status.Logged = false
	if a.badgeCounts() != (badgeCounts{}) || badgeText(0) != "" || badgeText(100) != "99+" || badgeText(99) != "99" {
		t.Fatal("badge boundaries")
	}
}
