package control

import (
	"testing"
	"time"
)

func TestFCSlicesRenewal(t *testing.T) {
	start := time.Date(2026, 1, 31, 0, 10, 0, 0, fcZone)
	paid := start.Unix() - 2
	end := time.Date(2026, 6, 3, 0, 10, 0, 0, fcZone).Unix()
	rows := []fcTerm{
		{Order: "first", Kind: 1, Months: 1, Paid: paid, Updated: paid + 3, Expiry: end, Captured: paid + 7200, Current: true},
		{Order: "next", Kind: 2, Months: 3, Paid: paid + 3600, Current: true},
	}
	got := fcSlices(rows)
	if len(got) != 4 || got[0].start != start.Unix() || got[0].end != got[1].start || got[1].order != "next" || got[1].seq != 1 || got[3].end != end {
		t.Fatal(got)
	}
	for _, change := range []func([]fcTerm){
		func(r []fcTerm) { r[0].Expiry += 86400 },
		func(r []fcTerm) { r[0].Credited = true },
		func(r []fcTerm) { r[0].Kind = 2 },
		func(r []fcTerm) { r[1].Kind = 4 },
		func(r []fcTerm) { r[1].Current = false },
		func(r []fcTerm) { r[1].Paid = 0 },
	} {
		r := append([]fcTerm(nil), rows...)
		change(r)
		if got := fcSlices(r); len(got) != 0 {
			t.Fatal("unexpected credit", got)
		}
	}
}
