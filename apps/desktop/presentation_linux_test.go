//go:build linux && !android

package main

import (
	"fastcat.local/platform/sdk/client"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"fastcat.local/platform/api"
	"github.com/ebitengine/purego"
)

// Only run in the private Xvfb display and session bus of the GTK lab.
func TestGTKPresentation(t *testing.T) {
	if os.Getenv("FCP_GTK_CHECK") != "1" {
		t.Skip("isolated GTK lab required")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	g := &gtkUI{}
	if err := g.bind(); err != nil {
		t.Fatal(err)
	}
	defer g.destroy(g.win)
	defer g.closeLauncher()
	a := &app{page: "store", lab: true}
	a.status.Logged = true
	for _, id := range []string{"Lite", "Standard", "Unlimited", "Plus"} {
		a.overview.Store = append(a.overview.Store, api.CatalogItem{
			Name: id, Product: api.Product{Plan: id, Visible: true}, Devices: 3, Quota: 100 << 30,
			Offer: &api.StoreOffer{Periods: []api.PeriodEstimate{{Months: 1, Total: 1200}}},
		})
	}
	p := a.store()
	p.badges = badgeCounts{home: 2, chat: 3, coupons: 9}
	g.display(p)
	g.present(g.win)
	g.setWindowIcon()
	if g.feedbackLabel == 0 {
		t.Fatal("missing GTK status overlay")
	}
	viewport, focus := g.content, g.focusedWidget(g.win)
	g.showFeedback(tr(fcFeedbackCode))
	g.showFeedback(tr(fcFeedbackFailed))
	g.showFeedback("")
	if g.content != viewport || g.focusedWidget(g.win) != focus {
		t.Fatal("feedback changed focus or viewport")
	}
	if g.session == 0 || g.launcherCount != 5 || len(g.plans.cards) != 4 {
		t.Fatal("missing session or plan widgets")
	}
	for _, tc := range []struct {
		width int32
		cols  int
	}{{770, 1}, {1000, 2}, {1350, 3}, {775, 1}} {
		g.size(g.win, tc.width, 730)
		// Wait for both the window and the grid to receive their new allocation.
		until := time.Now().Add(2 * time.Second)
		for time.Now().Before(until) {
			for n := 0; n < 64 && g.iteration(0, 0) != 0; n++ {
			}
			g.layoutPlans()
			if g.widgetWidth(g.win) == tc.width && g.plans.gridSize.columns == tc.cols &&
				int(g.widgetWidth(g.plans.cards[0]))+28 == g.plans.gridSize.card {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		layout := g.plans.gridSize
		size := float64(g.fontSize(g.fontDescription(g.fontContext(g.content)))) / 1024
		t.Logf("window=%d body=%d scroll=%d grid=%+v allocated=%d font=%.1f", g.widgetWidth(g.win), g.widgetWidth(g.content), g.widgetWidth(g.plans.scroll), layout, g.widgetWidth(g.plans.cards[0])+28, size)
		if size < 17.4 || size > 17.6 {
			t.Fatalf("large GTK font was not limited to 125%%: %v", size)
		}
		if g.widgetWidth(g.win) != tc.width {
			t.Fatal("window resize did not settle")
		}
		if layout.columns != tc.cols {
			t.Errorf("wanted %d columns", tc.cols)
		}
		for _, card := range g.plans.cards {
			if width := int(g.widgetWidth(card)) + 28; width != layout.card {
				t.Errorf("card expected width %d got %d", layout.card, width)
				break
			}
		}
	}
	p.badges = badgeCounts{home: 2, coupons: 9}
	g.display(page{keep: true, badges: p.badges})
	if g.launcherCount != 2 || len(g.plans.cards) != 4 {
		t.Fatal("a read receipt must only update the count")
	}
	testGTKScroll(t, g, a, p)
	// Dispatch real GTK clicked signals while a slow poll owns the worker.
	// Also exercise the distinction between the sidebar and an in-page reload.
	a.refreshAt = time.Now().Add(time.Minute)
	a.prepareRoots(&p)
	g.w = &window{ui: g, current: p, in: make(chan event, 1), pending: true, passive: true}
	for _, id := range []string{"profile", "home", "store", "invite", "home", "profile", "store"} {
		if !g.activate("@tab:"+id, nil) || g.w.current.section != id || g.w.queued != nil || len(g.w.in) != 0 || g.launcherCount != 2 {
			t.Fatalf("native navigation blocked or made a request for %s", id)
		}
	}
	// Exercise native bubble rendering and the real editable control before and
	// after verification, including an operator starting a new consultation.
	a.page = "support"
	a.status.Remote.Features.Support = true
	chat := api.ChatPage{Thread: api.Thread{ID: "demo", Round: 1, Assigned: true, Owner: "Agent"}, Messages: []api.ChatMessage{
		{Seq: 2, Round: 1, Source: "human", Staff: true, Name: "Agent", Text: "first"},
		{Seq: 3, Round: 1, Source: "human", Staff: true, Name: "Agent", File: "example"},
		{Seq: 6, Round: 1, Source: "user", Text: "outgoing"},
	}}
	preview := a.previewChat(localConversation{ChatPage: chat, Draft: &localDraft{Thread: "demo", Round: 1, Text: "unsent"}})
	preview.badges = p.badges
	g.w.show(preview)
	if g.chatText() != "unsent" || g.fields["file"] == 0 {
		t.Fatal("missing chat preview, editor or attachment")
	}
	g.set(g.fields["text"], "edited")
	verified := a.renderChat(chat, 0)
	verified.badges = p.badges
	g.w.show(verified)
	if g.chatText() != "edited" {
		t.Fatal("verification lost typing")
	}
	g.w.show(preview)
	g.set(g.fields["text"], "new text")
	g.set(g.fields["file"], "old.png")
	chat.Thread.Round++
	verified = a.renderChat(chat, 0)
	verified.badges = p.badges
	g.w.show(verified)
	if g.chatText() != "new text" || g.get(g.fields["file"]) != "" {
		t.Fatal("round change lost typing or retained a stale attachment")
	}
	t.Log("native support preview, bubbles, composer and draft transition passed")
	testGTKServicePages(t, g, a)
	testGTKRouteControls(t, g)
	testGTKHome(t, g)
	g.w = nil
	g.closeLauncher()
	if g.launcherCount != 0 || g.session != 0 {
		t.Fatal("launcher badge was not cleared at exit")
	}
}

// Exercise the real GtkAdjustment rather than merely checking a Go field.
func testGTKScroll(t *testing.T, g *gtkUI, a *app, original page) {
	t.Helper()
	lib, err := purego.Dlopen("libgtk-4.so.1", purego.RTLD_NOW)
	if err != nil {
		t.Fatal(err)
	}
	defer purego.Dlclose(lib)
	var scrollTo func(uintptr, float64)
	purego.RegisterLibFunc(&scrollTo, lib, "gtk_adjustment_set_value")
	settle := func() {
		for until := time.Now().Add(180 * time.Millisecond); time.Now().Before(until); {
			for n := 0; n < 64 && g.iteration(0, 0) != 0; n++ {
			}
			g.layoutPlans()
			time.Sleep(4 * time.Millisecond)
		}
	}
	g.w = &window{ui: g, next: time.Now().Add(time.Hour)}
	for _, id := range []string{"invite", "profile", "store"} {
		p := a.rootPage(id)
		p.badges = original.badges
		for range 20 {
			p.note("scroll test")
		}
		g.w.show(p)
		settle()
		viewport := g.plans.scroll
		adj := g.adjustment(viewport)
		scrollTo(adj, 80)
		if g.currentScroll(adj) != 80 || g.w.scrollUntil.IsZero() {
			t.Fatalf("%s: no native scroll", id)
		}
		target := p
		target.rows = append([]item(nil), p.rows...)
		target.rows[len(target.rows)-1].text = "updated"
		target.badges.coupons++
		if !g.w.refreshList(target) || g.w.pendingRows == nil || g.badges != target.badges {
			t.Fatalf("%s: update not deferred or stale badge", id)
		}
		scrollTo(adj, 120)
		settle()
		g.w.tick()
		settle()
		if g.w.pendingRows != nil || g.w.current.rows[len(p.rows)-1].text != "updated" || viewport != g.plans.scroll || g.adjustment(viewport) != adj || g.currentScroll(adj) != 120 {
			t.Fatalf("%s: scroll or update lost", id)
		}
		if id == "store" && len(g.plans.cards) != 4 {
			t.Fatal("store grid lost")
		}
		t.Logf("%s: GTK scrolled 80 to 120, after refresh %.0f", id, g.currentScroll(adj))
	}
	g.w.show(original)
	a.page = original.section
	g.w = nil
}

func testGTKServicePages(t *testing.T, g *gtkUI, a *app) {
	t.Helper()
	a.page = "tools"
	g.w = &window{ui: g, in: make(chan event, 1)}
	d := dnsForm{DNS: "1.1.1.1", ProxyDNS: "9.9.9.9", DNSMode: "redir-host"}
	a.dns = dnsEditor{saved: d, draft: d}
	g.w.show(a.dnsPage())
	if !g.activate("tool:dnsGroup:proxyDNS", nil) {
		t.Fatal("missing native proxy resolver")
	}
	ev := <-g.w.in
	if ev.action != "tool:dnsGroup:proxyDNS" {
		t.Fatal(ev.action)
	}
	edit, err := a.toolAction("dnsGroup:proxyDNS", nil)
	if err != nil {
		t.Fatal(err)
	}
	g.w.pending = false
	g.w.show(edit)
	text := "9.9.9.9\nhttps://dns.example.org/dns-query"
	if !g.activate("tool:saveGroup:proxyDNS", map[string]string{"addresses": text}) {
		t.Fatal("missing native save")
	}
	ev = <-g.w.in
	if ev.action != "tool:saveGroup:proxyDNS" || ev.fields["addresses"] != text {
		t.Fatalf("incorrect native DNS draft: %v", ev.fields)
	}
	g.w.pending = false
	a.dns.draft.DNSDisabled = true
	g.w.show(a.dnsPage())
	if g.activate("tool:dnsGroup:proxyDNS", nil) || g.activate("tool:dnsToggle:aaaa", nil) {
		t.Fatal("disabled fields still interactive")
	}
	a.dns.draft = d
	a.overview.Devices = []api.Device{{ID: "this", Name: "Personal laptop", Platform: "linux", OSVersion: "6.6", Current: true, VPNState: "online", Version: "3.8.0", LastSeen: 1798620000}, {ID: "other", Name: "Desk PC", Platform: "windows", Version: "3.8.0", LastSeen: 1798620000}, {ID: "removed", Name: "Phone", RemovedAt: 1798620000, SessionState: "signed_out"}}
	devicePage := a.devices()
	sample := a.servicePage(tr("使用文档"), "profile")
	sample.guideRows([]api.Article{{Kind: "guide", ID: "1", Category: "Help", Title: "Connecting with the same account on another device", Updated: 1798620000}, {Kind: "guide", ID: "2", Category: "Help", Title: strings.Repeat("A", 150)}})
	order := api.Order{ID: "123", Number: "FCSAMPLE3482319378", Created: 1798620000, State: "pending", Quote: api.Quote{Action: "purchase", PlanName: "Family subscription with additional devices", Months: 12, Payable: 23900, Final: 23900, PlanQuota: 50 << 30}}
	a.orderList = orderFeed{rows: []api.Order{order}, limit: 1, current: order}
	data := trafficReport{}
	for i := range 22 {
		data.Days = append(data.Days, trafficDay{Day: time.Unix(1798620000-int64(i)*86400, 0).Format("2006-01-02"), Up: 10 << 20, Down: 32 << 20, Billed: 84 << 20})
	}
	traffic := a.trafficPage(data)
	report := checkReport{Items: []client.Result{{Service: "Google", Status: "ok", Section: "AI 服务", Millis: 232}, {Service: "Netflix", Status: "restricted", Section: "流媒体", Detail: "HTTP 403"}}}
	settle := func() {
		for until := time.Now().Add(120 * time.Millisecond); time.Now().Before(until); {
			for n := 0; n < 64 && g.iteration(0, 0) != 0; n++ {
			}
			time.Sleep(4 * time.Millisecond)
		}
	}
	pages := []page{devicePage, a.orderCards(), a.orderReceipt(), sample, a.dnsPage(), a.checksPage(checkPage{op: "toolStatus", data: report}), a.checksPage(checkPage{op: "lineCheck", domain: "www.google.com"}), a.checksPage(checkPage{op: "mediaCheck", data: report}), traffic}
	for i, p := range pages {
		p.theme = yn(i%2 == 0, "light", "dark")
		g.w.show(p)
		settle()
		if g.widgetWidth(g.win) > 775 || g.widgetWidth(g.content) <= 0 || g.widgetWidth(g.content) > g.widgetWidth(g.plans.scroll) {
			t.Fatalf("large text widened service page %s to %d (%d/%d)", p.title, g.widgetWidth(g.win), g.widgetWidth(g.content), g.widgetWidth(g.plans.scroll))
		}
		if i == 0 {
			if !g.activate("remove:this", nil) || (<-g.w.in).action != "remove:this" {
				t.Fatal("self removal button missing")
			}
			g.w.pending = false
		}
		if p.check != nil && p.check.op == "lineCheck" && g.activate("tool:runNetwork", nil) {
			t.Fatal("disconnected diagnostic enabled")
		}
	}
	lib, err := purego.Dlopen("libgtk-4.so.1", purego.RTLD_NOW)
	if err != nil {
		t.Fatal(err)
	}
	defer purego.Dlclose(lib)
	var scrollTo func(uintptr, float64)
	purego.RegisterLibFunc(&scrollTo, lib, "gtk_adjustment_set_value")
	adj := g.adjustment(g.plans.scroll)
	scrollTo(adj, g.upperScroll(adj))
	if len(g.w.in) != 1 || (<-g.w.in).action != "moreTraffic" {
		t.Fatal("last row did not request older records")
	}
	pos := g.currentScroll(adj)
	g.w.pending = false
	next := a.moreTraffic()
	next.theme = "light"
	g.w.show(next)
	settle()
	if g.currentScroll(adj) != pos || len(g.w.in) != 0 {
		t.Fatal("jumped or requested duplicate page")
	}
	t.Log("native service pages, multi-line DNS, disabled state, current device and automatic pagination passed")
}

// Exercise the GTK switch signal without loading a real account, contacting
// the service or creating a network adapter.
func testGTKRouteControls(t *testing.T, g *gtkUI) {
	t.Helper()
	a := &app{page: "lines", selected: "one"}
	a.status.Logged = true
	a.applyLines(api.Network{
		Lines:  []api.Line{{ID: "one", Name: "First"}, {ID: "other", Name: "Unpaired"}},
		Groups: []api.Group{{ID: "east", Name: "East", Lines: []string{"one"}}},
	})
	p := a.lines()
	for _, id := range []string{"fold:east", "group:east", "latency:group:east", "choose:one", "latency:choose:one"} {
		g.w = &window{ui: g, in: make(chan event, 1)}
		g.w.show(p)
		if !g.activate(id, nil) || len(g.w.in) != 1 || (<-g.w.in).action != id {
			t.Fatalf("GTK route action %s was not independent", id)
		}
		g.running(false)
	}
	t.Log("GTK independent disclosure, choice and retest controls passed")
}

func testGTKHome(t *testing.T, g *gtkUI) {
	t.Helper()
	lib, err := purego.Dlopen("libgtk-4.so.1", purego.RTLD_NOW)
	if err != nil {
		t.Fatal(err)
	}
	defer purego.Dlclose(lib)
	var height, resizable, isVisible func(uintptr) int32
	var popup func(uintptr)
	purego.RegisterLibFunc(&height, lib, "gtk_widget_get_height")
	purego.RegisterLibFunc(&resizable, lib, "gtk_window_get_resizable")
	purego.RegisterLibFunc(&isVisible, lib, "gtk_widget_get_visible")
	purego.RegisterLibFunc(&popup, lib, "gtk_popover_popup")
	a := &app{page: "home"}
	a.status.Logged = true
	a.status.Remote.Features.Support = true
	a.overview.Account = api.Account{Plan: "demo", Quota: 100, Expires: time.Now().Unix() + 86400*30}
	a.alerts.cards = []desktopAnnouncement{{ID: "one", Title: "First"}, {ID: "two", Title: "Second"}}
	g.w = &window{ui: g, in: make(chan event, 2)}
	g.fixWindow()
	render := func() {
		p, _ := a.home()
		p.badges = g.badges
		g.w.show(p)
		for until := time.Now().Add(210 * time.Millisecond); time.Now().Before(until); {
			for n := 0; n < 64 && g.iteration(0, 0) != 0; n++ {
			}
			g.layoutPlans()
			time.Sleep(4 * time.Millisecond)
		}
	}
	control := func(name string) uintptr {
		for widget, id := range g.id {
			if id == name {
				return widget
			}
		}
		t.Fatalf("missing %s", name)
		return 0
	}
	render()
	if g.widgetWidth(g.win) != desktopWidth || height(g.win) != desktopHeight || resizable(g.win) != 0 || g.widgetWidth(g.home.panel) != homeWidth {
		t.Fatalf("window %dx%d, home %d", g.widgetWidth(g.win), height(g.win), g.widgetWidth(g.home.panel))
	}
	header, panel := g.home.header, g.home.panel
	if g.hasParent(control("inbox"), header) == 0 || g.hasParent(control("support"), header) == 0 || g.hasParent(control("full-tunnel"), g.home.popover) == 0 {
		t.Fatal("shortcut placement")
	}
	power := control("connect")
	if g.widgetWidth(power) != height(power) {
		t.Fatal("power must be round")
	}
	g.running(true)
	g.startConnection()
	if isVisible(g.home.power) != 0 || isVisible(g.home.spinner) == 0 || g.isSensitive(header) != 0 {
		t.Fatal("pending controls")
	}
	g.running(false)
	if isVisible(g.home.power) == 0 || isVisible(g.home.spinner) != 0 || g.isSensitive(header) == 0 {
		t.Fatal("restored controls")
	}
	if !g.activate("noticeRotate:1", nil) || len(g.w.in) != 1 {
		t.Fatal("missing dot action")
	}
	update, err := a.handle(<-g.w.in)
	if err != nil || update.slide == nil {
		t.Fatal("slide action", err)
	}
	g.w.pending = false
	g.w.updateSlide(update.slide)
	if g.home.header != header || g.home.panel != panel || g.id[g.home.pages[g.home.slot].article] != "noticeArticle:two" {
		t.Fatal("carousel should preserve the rest of the tree")
	}
	toggle := control("full-tunnel")
	popup(g.home.popover)
	g.setSwitch(toggle, 1)
	if len(g.w.in) != 1 || (<-g.w.in).action != "full-tunnel" {
		t.Fatal("switch failed to dispatch")
	}
	g.w.pending = false
	a.restoreTransport("tun")
	a.status.Connected = true
	render()
	if g.isSensitive(control("full-tunnel")) != 0 {
		t.Fatal("TUN should lock while connected")
	}
	if g.widgetWidth(control("disconnect")) != height(control("disconnect")) {
		t.Fatal("connected power changed shape")
	}
	t.Log("GTK fixed window, actions, slide, transport and connected controls passed")
}
