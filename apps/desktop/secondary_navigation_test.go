package main

import (
	"slices"
	"testing"

	"fastcat.local/platform/api"
)

func checkMemberDetail(t *testing.T, p page, tab, parent string) {
	t.Helper()
	if p.tab() != tab || !slices.ContainsFunc(p.tabs, func(r item) bool { return r.id == tab }) {
		t.Fatalf("%s: missing active sidebar item %s", p.title, tab)
	}
	if b := p.shortcut; b.text != tr("返回") || b.id != parent || !b.toolbar || b.badged() {
		t.Fatalf("%s: expected header back to %s without an unread count, got %+v", p.title, parent, b)
	}
	for _, r := range p.rows {
		if r.text == tr("返回") {
			t.Fatalf("%s: duplicate back action", p.title)
		}
	}
}

func TestMemberDetailNavigation(t *testing.T) {
	a := app{lab: true}
	a.status.Logged = true
	a.page = "lines"
	checkMemberDetail(t, a.lines(), "home", "home")
	a.page = "support"
	checkMemberDetail(t, a.renderChat(api.ChatPage{}, 0), "home", "home")
	a.page = "identity"
	checkMemberDetail(t, a.identity(), "profile", "profile")
	for _, action := range []string{"avatar", "emailChange", "closeAccount"} {
		checkMemberDetail(t, a.identityForm(action), "profile", "identity")
	}
	for action, parent := range map[string]string{"deposit": "wallet", "password": "identity", "redeem": "profile"} {
		a.page = action
		checkMemberDetail(t, a.form(action), "profile", parent)
	}
	a.page = "devices"
	checkMemberDetail(t, a.devices(), "profile", "profile")
	a.page = "content"
	p := a.frame(tr("文档"))
	p.backTo("profile")
	p.guideRows(nil)
	checkMemberDetail(t, p, "profile", "profile")
	a.page = "traffic"
	checkMemberDetail(t, a.trafficPage(trafficReport{}), "profile", "profile")
	a.page = "tools"
	checkMemberDetail(t, a.toolMenu(), "profile", "profile")
	a.page = "coupons"
	checkMemberDetail(t, a.coupons(), "store", "store")
}

func TestOrderSidebarFollowsSource(t *testing.T) {
	a := app{page: "checkout", lab: true}
	a.status.Logged = true
	for parent, tab := range map[string]string{"store": "store", "coupons": "store", "home": "home", "profile": "profile", "deposit": "profile"} {
		p := a.frame(tr("确认订单"))
		p.backTo(parent)
		checkMemberDetail(t, p, tab, parent)
	}
}
