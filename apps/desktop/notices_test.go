package main

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"fastcat.local/platform/api"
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

func TestToolbarCountsIndependentOfLayout(t *testing.T) {
	a := &app{page: "store"}
	a.status.Logged = true
	a.status.Remote.Features.Support = true
	a.alerts.unread, a.unread = 4, 2
	a.overview.Coupons = []api.WalletCoupon{
		{State: "available"}, {State: "available", Blocked: "no_matching_plan"},
		{State: "reserved"}, {State: "pending"}, {State: "expired"},
	}
	p := a.store()
	if !p.shortcut.badged() || p.shortcut.id != "coupons" || p.badges.count("coupons") != 1 ||
		p.badges.count("store") != 0 || p.badges.count("home") != 6 {
		t.Fatalf("store toolbar counts: %+v", p.badges)
	}
	a.noticesButton(&p)
	p.shortcut.detail, p.support.detail = "pair-left", "pair-right"
	if !p.shortcut.badged() || !p.support.badged() ||
		p.badges.count(p.shortcut.id) != 4 || p.badges.count(p.support.id) != 2 {
		t.Fatal("toolbar lost badges when laid out in a pair")
	}
	for _, r := range []item{{kind: "button", id: "inbox", detail: "tab-first"}, {kind: "button", id: "support"}, {kind: "button", id: "coupons"}} {
		if r.badged() {
			t.Fatal("inline controls must not inherit the toolbar counter")
		}
	}
	a.status.Logged = false
	if a.badgeCounts() != (badgeCounts{}) {
		t.Fatal("logged out badges")
	}
}

func TestRootUnreadAndModeOrder(t *testing.T) {
	a := &app{page: "home", lab: true}
	a.status.Logged = true
	a.status.Remote.Features.Support = true
	a.alerts.unread = 12
	a.overview.Marketing.Unread = 1
	a.unread = 5
	p, err := a.home()
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]int{"home": 18, "inbox": 13, "profile": 0, "support": 5, "store": 0, "invite": 0} {
		if got := p.badges.count(id); got != want {
			t.Fatalf("%s unread=%d want %d", id, got, want)
		}
	}
	index := slices.IndexFunc(p.rows, func(r item) bool { return r.id == "lines" })
	if index < 2 || p.rows[index-2].id != "routing-mode:rule" || p.rows[index-1].id != "routing-mode:global" || p.rows[index].detail != "" {
		t.Fatal("mode must precede routes")
	}
	if p.rows[index-2].kind != "primary" || p.rows[index-1].kind != "button" || !p.rows[index].menuRow || p.rows[index].value != tr(fcAuto) {
		t.Fatal("home should show rule mode and automatic selection separately")
	}
	a.status.RouteMode, a.status.Connected, a.status.Name = "global", true, "SG-1"
	connected, err := a.home()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range connected.rows {
		if r.id == "routing-mode:global" && r.kind != "primary" || r.id == "lines" && r.value != "SG-1" {
			t.Fatal("home should show global mode and connected node separately")
		}
	}
	for _, view := range []page{p, connected} {
		power := slices.IndexFunc(view.rows, item.powerButton)
		if power < 0 || power+1 >= len(view.rows) || !strings.HasPrefix(view.rows[power+1].detail, "connection-") {
			t.Fatal("connection status should follow the power button")
		}
	}
	a.alerts.unified = true
	a.status.Remote.Features.Support = false
	b := a.badgeCounts()
	if b.count("home") != 12 || b.count("inbox") != 12 || b.count("profile") != 0 || b.chat != 0 {
		t.Fatal(b)
	}
	a.status.Logged = false
	if a.badgeCounts() != (badgeCounts{}) || badgeText(0) != "" || badgeText(100) != "99+" || badgeText(99) != "99" {
		t.Fatal("badge boundaries")
	}
}

func TestHomeInformation(t *testing.T) {
	a := &app{}
	a.overview.Account.Expires = time.Now().Unix() + 86400*10
	a.overview.Account.Quota = 100
	a.alerts.cards = []desktopAnnouncement{{ID: "expired", Ends: 1}, {ID: "news", Title: "Hello"}, {ID: "hidden", Seen: 1}, {ID: "read", Seen: 1, Pinned: true}}
	var p page
	if !a.homeNews(&p) || p.rows[1].id != "noticeArticle:news" || p.rows[2].id != "noticeAnnouncements" || !strings.Contains(p.rows[0].text, "NEW") {
		t.Fatal(p.rows)
	}
	a.alerts.position = -1
	p = page{}
	if !a.homeNews(&p) || p.rows[1].id != "noticeArticle:read" || strings.Contains(p.rows[0].text, "NEW") {
		t.Fatal(p.rows)
	}
	a.status.Connected = true
	if a.homeNews(&p) {
		t.Fatal("connected")
	}
	a.status.Connected = false
	a.status.Recovering = true
	if a.homeNews(&p) {
		t.Fatal("recovering")
	}
	a.status.Recovering = false
	a.overview.Account.Used = 100
	if a.homeNews(&p) {
		t.Fatal("quota")
	}
}

func TestBadgeCacheIsScoped(t *testing.T) {
	a := &app{dir: t.TempDir()}
	a.status.Logged = true
	a.status.UnreadScope = "one"
	a.unread, a.alerts.unread = 3, 5
	a.cacheBadges()
	b := &app{dir: a.dir}
	b.status.Logged = true
	b.status.UnreadScope = "two"
	b.restoreBadges()
	if b.unread != 0 || b.alerts.unread != 0 {
		t.Fatal("cross-account badges")
	}
	b.status.UnreadScope = "one"
	b.restoreBadges()
	if b.unread != 3 || b.alerts.unread != 5 {
		t.Fatal("missing startup badges")
	}
}

func TestLegacyCategoryBadgesNotRestored(t *testing.T) {
	a := &app{dir: t.TempDir()}
	a.status.Logged = true
	a.status.UnreadScope = "current"
	a.status.Remote.Features.Support = true
	if err := atomicFile(filepath.Join(a.dir, "unread.json"), []byte(`{"Scope":"current","Chat":2,"Notices":1,"Tabs":{"Profile":1,"Invite":1,"Store":1}}`)); err != nil {
		t.Fatal(err)
	}
	a.restoreBadges()
	b := a.badgeCounts()
	if b.count("home") != 3 || b.count("inbox") != 1 || b.count("support") != 2 || b.count("profile")+b.count("store")+b.count("invite") != 0 {
		t.Fatal(b)
	}
}

func TestLoginRequiresConsent(t *testing.T) {
	for _, action := range []string{"signin", "signup", "qr", "legacy-signin"} {
		a := &app{page: "login"}
		p, err := a.handle(event{action: action})
		if err != nil || p.notice == "" || a.status.Logged {
			t.Fatalf("%s consent guard failed: %v", action, err)
		}
	}
}
