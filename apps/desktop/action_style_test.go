package main

import "testing"

func TestNativeActionSizing(t *testing.T) {
	for _, tc := range []struct {
		row             item
		height          int
		capsule, danger bool
	}{
		{item{kind: "primary", id: "checkout"}, fcHeightAction, true, false},
		{item{kind: "button", id: "advance"}, fcHeightAction, true, false},
		{item{kind: "button", id: "withdraw"}, fcHeightAction, true, false},
		{item{kind: "button", id: "back"}, fcHeightMedium, true, false},
		{item{kind: "button", id: "logout"}, fcHeightAction, true, true},
		{item{kind: "button", id: "closeAccount"}, fcHeightAction, true, true},
		{item{kind: "button", id: "remove:7", detail: "device-remove"}, fcHeightSmall, true, true},
		{item{kind: "primary", id: "routing-mode:global"}, fcHeightMedium, false, false},
		{item{kind: "button", id: "routing-mode:rule"}, fcHeightMedium, false, false},
		{item{kind: "button", id: "lines", menuRow: true}, fcHeightNode, false, false},
		{item{kind: "button", id: "guide:42", menuRow: true}, fcHeightDetail, false, false},
		{item{kind: "button", id: "tools", menuRow: true}, fcHeightMenu, false, false},
		{item{kind: "button", id: "choose:7", detail: "30 ms"}, fcHeightNode, false, false},
		{item{kind: "button", id: "support", toolbar: true}, fcHeightIcon, false, false},
		{item{kind: "button", id: "period", period: &periodChoice{}}, fcHeightDetail, false, false},
		{item{kind: "metric", id: "traffic"}, fcHeightFeature, false, false},
	} {
		r := tc.row
		if r.minHeight() != tc.height || r.capsule() != tc.capsule || r.destructive() != tc.danger {
			t.Errorf("%s: got %d, capsule %v, destructive %v", r.id, r.minHeight(), r.capsule(), r.destructive())
		}
	}
	if (item{kind: "primary", id: "connect"}).capsule() {
		t.Error("power control must stay circular")
	}
}

func TestConfirmationStyleByAction(t *testing.T) {
	a := new(app)
	for _, op := range []string{"logout", "cancel", "revoke", "closeAccount", "advance", "redeem", "transfer", "supportConsent"} {
		p := a.confirmAction("Title", "Body", "profile", op, nil)
		yes := p.rows[len(p.rows)-2]
		want := op == "logout" || op == "cancel" || op == "revoke" || op == "closeAccount" || op == "advance"
		if yes.id != "yes" || yes.destructive() != want {
			t.Errorf("confirmation %s has incorrect role", op)
		}
	}
}

func TestHomeCardEndsBeforeConnectionControls(t *testing.T) {
	a := &app{page: "home"}
	a.status.Logged = true
	p, err := a.home()
	if err != nil {
		t.Fatal(err)
	}
	if len(p.rows) == 0 || !p.rows[0].homeCard {
		t.Fatal("missing home information card")
	}
	pastInfo := false
	for _, r := range p.rows {
		if !r.homeCard {
			pastInfo = true
		}
		if r.homeCard && (pastInfo || r.powerButton() || r.menuRow || r.id == "full-tunnel" || r.id == "adapter") {
			t.Fatalf("home card contains unrelated action %q", r.id)
		}
	}
	if !pastInfo {
		t.Fatal("missing connection controls")
	}
}
