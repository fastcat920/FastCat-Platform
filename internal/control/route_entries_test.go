package control

import (
	"fastcat.local/platform/api"
	"strconv"
	"testing"
	"time"
)

func TestEntranceSelection(t *testing.T) {
	entries := []routeEntry{{Address: "primary", Weight: 3, Strategy: "weighted"}, {Address: "other", Weight: 1, Strategy: "weighted"}}
	count := 0
	for i := range 10000 {
		a, b := api.Line{ID: "abc"}, api.Line{ID: "abc"}
		assignEntrances(&a, strconv.Itoa(i), entries)
		assignEntrances(&b, strconv.Itoa(i), entries)
		if a.Address != b.Address || a.Entrances.Fallback[0] == a.Address {
			t.Fatal("unstable choice")
		}
		if a.Address == "primary" {
			count++
		}
	}
	if count < 7300 || count > 7700 {
		t.Fatal("unexpected weight ratio", count)
	}
	l := api.Line{}
	entries[0].Strategy = "fixed"
	assignEntrances(&l, "d", entries)
	if l.Address != "primary" || l.Entrances != nil {
		t.Fatal("fixed")
	}
	entries[0].Strategy = "auto"
	assignEntrances(&l, "d", entries)
	if l.Entrances == nil || !l.Entrances.Race {
		t.Fatal("racing disabled")
	}
}

func TestGTMSelection(t *testing.T) {
	a, b := int64(9), int64(5)
	items := []routeEntry{{Address: "192.0.2.1:40780", Weight: 2, Active: &a, Strategy: "least"}, {Address: "192.0.2.2:40780", Weight: 1, Active: &b, Strategy: "least"}}
	l := api.Line{ID: "chain"}
	assignEntrances(&l, "device", items)
	if l.Address != items[0].Address {
		t.Fatal("did not normalize by weight", l)
	}
	a = 20
	assignEntrances(&l, "device", items)
	if l.Address != items[1].Address {
		t.Fatal("did not select lighter front", l)
	}
	items[0].Domain = "sg.example.invalid"
	items[0].Delivery = "hybrid"
	assignEntrances(&l, "device", items)
	if l.Address != "sg.example.invalid:40780" || l.Entrances.Race || len(l.Entrances.Fallback) != 2 || l.Entrances.Fallback[0] != items[1].Address {
		t.Fatal("bad hybrid order", l)
	}
	items[0].Delivery = "gtm"
	assignEntrances(&l, "device", items)
	if l.Address != "sg.example.invalid:40780" || l.Entrances != nil {
		t.Fatal("exposed address", l)
	}
	if err := prepareDelivery(&request{zone: "example.invalid"}, &api.RouteInput{Delivery: "gtm", GTMDomain: "sg.example.invalid", Mode: "forward"}, "ln-a"); err == nil {
		t.Fatal("reserved hostname accepted")
	}
}

func TestGTMSnapshot(t *testing.T) {
	var cache gtmSnapshot
	now := time.Now()
	first := int64(37)
	second := int64(9)
	domain := "ln-a.example.invalid"
	data := &gtmRecords{at: now, names: map[string][]routeEntry{domain: {
		{Strategy: "least", Address: "192.0.2.1", Active: &first, Weight: 2},
		{Strategy: "least", Address: "192.0.2.2", Active: &second, Weight: 1},
		{Strategy: "least", Address: "2001:db8::1", Active: &first, Weight: 1},
	}}}
	cache.current.Store(data)
	for v6, want := range map[bool]string{true: "2001:db8::1", false: "192.0.2.2"} {
		if ip, known, fresh := cache.answer(domain, v6, 0); !fresh || !known || ip.String() != want {
			t.Fatalf("bad GTM answer %+v", ip)
		}
	}
	cache.current.Store(&gtmRecords{at: now.Add(-31 * time.Second), names: data.names})
	if _, _, fresh := cache.answer(domain, false, 99); fresh {
		t.Fatal("published expired records")
	}
}
