package control

import (
	"regexp"
	"testing"
	"time"
)

func TestOrderNumber(t *testing.T) {
	at := time.Date(2026, 12, 31, 16, 34, 59, 429000, time.UTC)
	expected := regexp.MustCompile("^20270101003459000429[1-9][0-9]{4}$")
	for range 40 {
		s, err := orderNumber(at)
		if err != nil || !expected.MatchString(s) {
			t.Fatal(s, err)
		}
	}
}

func TestLegacyPlanTimeline(t *testing.T) {
	start := time.Date(2024, 1, 31, 12, 0, 0, 0, time.UTC).Unix()
	feb := time.Date(2024, 2, 29, 12, 0, 0, 0, time.UTC).Unix()
	mar := time.Date(2024, 3, 31, 12, 0, 0, 0, time.UTC).Unix()
	if shift(start, 1) != feb || shift(start, 2) != mar {
		t.Fatal("unexpected monthly boundaries")
	}
	items := []historicPlan{
		{plan: "a", amount: 60, paid: start, months: 1},
		{plan: "a", amount: 60, paid: start + 100, months: 1},
		{plan: "b", amount: 80, paid: start + 200, months: 1, livePlan: "b", expires: shift(start+200, 1)},
	}
	idx := replayHistory(items, start+300)
	if idx != 2 || items[0].kind != "first" || items[1].kind != "renew" || items[2].kind != "change" || items[1].starts != feb {
		t.Fatalf("%d %+v", idx, items)
	}
	items[1].paid = start
	if replayHistory(items, start+300) != len(items) || items[0].kind != "legacy" {
		t.Fatal("ambiguous order")
	}
}
