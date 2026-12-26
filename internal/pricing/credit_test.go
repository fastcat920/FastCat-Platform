package pricing

import (
	"fastcat.local/platform/api"
	"math"
	"testing"
)

func TestCreditMonthlyAndAnnual(t *testing.T) {
	mk := func(n int, cost int64) []Period {
		var out []Period
		for i := range n {
			out = append(out, Period{Number: "source", Starts: int64(i * 30), Ends: int64(i*30 + 30), Sequence: i + 1, Months: n, Basis: cost})
		}
		return out
	}
	for _, v := range []struct {
		name, method               string
		periods                    []Period
		now, used, current, future int64
	}{
		{"monthly traffic", "combined", mk(1, 3000), 10, 150, 1500, 0},
		{"monthly time", "combined", mk(1, 3000), 10, 10, 2000, 0},
		{"annual", "combined", mk(12, 24000), 105, 210, 600, 16000},
		{"annual exhausted", "combined", mk(12, 24000), 105, 370, 0, 16000},
		{"annual time only", "time", mk(12, 24000), 105, 300, 1000, 16000},
		{"disabled", "none", mk(12, 24000), 105, 0, 0, 0},
		{"fractional cents", "combined", mk(12, 1001), 0, 0, 83, 918},
		{"expired", "combined", mk(1, 1001), 30, 0, 0, 0},
		{"refunded", "combined", mk(1, 0), 10, 0, 0, 0},
	} {
		t.Run(v.name, func(t *testing.T) {
			d := api.ChangeDetail{Method: v.method, At: v.now, Expires: 360, Quota: 300}
			if err := Value(&d, v.periods, v.used); err != nil || d.Current != v.current || d.Future != v.future {
				t.Fatalf("%+v %v", d, err)
			}
		})
	}
	if ratio(MaxAmount, math.MaxInt64/2, math.MaxInt64) != MaxAmount/2 {
		t.Fatal("large quota")
	}
	p := mk(1, 3000)
	p[0].PreviousUsage = 180
	d := api.ChangeDetail{Method: "combined", At: 3, Expires: 30, Quota: 300}
	if err := Value(&d, p, 30); err != nil || d.Current != 900 {
		t.Fatal("reset recreated credit", d, err)
	}
}
func TestChangePricing(t *testing.T) {
	s := Status{Account: "buyer", Plan: "old", Expires: 500, Purchased: true, Change: &api.ChangeDetail{Current: 1000, Future: 4000}, Policy: &api.OrderPolicy{Surplus: "wallet"}, Balance: 500}
	p := api.CatalogItem{Product: api.Product{Plan: "next", Visible: true, Prices: []api.Price{{Months: 1, Amount: 3000}}}}
	cart := api.Cart{Action: "purchase", Plan: "next", Months: 1}
	q, err := Build(s, p, cart, 10)
	if err != nil || q.Final != 0 || q.Balance != 0 || q.Credit != 3000 || q.Returned != 2000 || q.Kind != "change" || q.Change.Forfeited != 0 {
		t.Fatal(q, err)
	}
	s.Policy.Surplus = "cap"
	q, err = Build(s, p, cart, 10)
	if err != nil || q.Returned != 0 || q.Change.Forfeited != 2000 {
		t.Fatal(q, err)
	}
	p.Prices[0].Amount = 6500
	q, err = Build(s, p, cart, 10)
	if err != nil || q.Credit != 5000 || q.Final != 1500 || q.Payable != 1000 || q.Balance != 500 || q.Monthly != 6500 {
		t.Fatal(q, err)
	}
}
