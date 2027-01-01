package main

import (
	"testing"

	"fastcat.local/platform/api"
)

func TestPlanGrid(t *testing.T) {
	for _, c := range []struct{ w, n, cols, width int }{
		{0, 2, 0, 0}, {375, 0, 0, 0}, {258, 8, 1, 258}, {619, 2, 1, 420}, {620, 2, 2, 304},
		{935, 4, 2, 420}, {936, 6, 3, 304}, {999, 1, 1, 420}, {1690, 2, 2, 420},
	} {
		v := fitPlans(c.w, c.n, fcPlanMin, fcPlanMax, fcActionGap)
		if v.columns != c.cols || v.card != c.width {
			t.Fatalf("space=%d n=%d: %+v", c.w, c.n, v)
		}
	}
	for w := 1; w < 4000; w++ {
		for _, count := range []int{1, 2, 3, 8, 32} {
			g := fitPlans(w, count, fcPlanMin, fcPlanMax, fcActionGap)
			used := g.columns*g.card + (g.columns-1)*fcActionGap + 2*g.offset
			if g.columns > count || g.offset < 0 || g.card < min(w, fcPlanMin) || g.card > fcPlanMax || used > w || w-used > 1 {
				t.Fatalf("%d/%d: %+v", w, count, g)
			}
		}
	}
}

func TestVisiblePlanGroups(t *testing.T) {
	a := &app{page: "store", lab: true}
	for _, id := range []string{"a", "hidden", "b"} {
		a.overview.Store = append(a.overview.Store, api.CatalogItem{
			Name: id, Product: api.Product{Plan: id, Visible: id != "hidden"},
			Offer: &api.StoreOffer{Periods: []api.PeriodEstimate{{Months: 1, Total: 100}}},
		})
	}
	n := 0
	for _, r := range a.store().rows {
		if r.planCard == 0 && n == 0 {
			continue
		}
		if r.kind == "heading" && (r.text == "a" || r.text == "b") {
			n++
		}
		if r.planCard != n {
			t.Fatalf("separated card %d: %+v", n, r)
		}
		if r.id == "purchase:b" && r.planCard != 2 {
			t.Fatal("wrong action")
		}
	}
	if n != 2 {
		t.Fatalf("expected 2 cards, got %d", n)
	}
}

func TestTextLimitAndLauncherBadge(t *testing.T) {
	if textPercent(0) != 100 || textPercent(90) != 90 || textPercent(110) != 110 || textPercent(200) != 125 {
		t.Fatal("font limits")
	}
	b := badgeCounts{home: 7, chat: 3, coupons: 9}
	if b.count("home") != 10 || b.count("inbox") != 7 || b.count("support") != 3 || b.count("profile") != 0 {
		t.Fatal("wrong badge scope")
	}
}

func TestUnreadMarkerIsIndependentOfTitle(t *testing.T) {
	var p page
	title := "● Example & <demo>"
	p.noticeButton(true, title, "notice:one")
	p.noticeButton(false, title, "notice:two")
	for i, r := range p.rows {
		if !r.capsule() || r.noticeLabel() != title || (r.detail == "unread") != (i == 0) {
			t.Fatalf("incorrect marker or changed title: %+v", r)
		}
	}
}
