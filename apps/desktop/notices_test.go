package main

import (
	"slices"
	"testing"
)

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
