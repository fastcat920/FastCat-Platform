package pricing

import (
	"fastcat.local/platform/api"
	"testing"
)

func TestEstimateBillingBoundary(t *testing.T) {
	c := api.Coupon{ID: "voucher", From: 1, Until: 60, Stackable: true, Discount: api.Discount{Type: "amount", Value: 200}, Periods: []int{1}}
	campaign := &api.Campaign{Name: "夏日", From: 1, Until: 60, AllowCoupon: true, AllowMember: true, Discount: api.Discount{Type: "amount", Value: 200}}
	p := api.CatalogItem{Devices: 2, Product: api.Product{Visible: true, Plan: "new", Prices: []api.Price{{Months: 12, Amount: 16000}, {Months: 0, Amount: 1}, {Months: 1, Amount: 2000, Campaign: campaign}, {Months: 3, Amount: 4500}}}}
	s := Status{Purchased: true, Expires: 100, Plan: "old", Balance: 500, MemberBP: 1000, Policy: &api.OrderPolicy{Surplus: "wallet"}, Change: &api.ChangeDetail{Current: 400}, Coupons: []api.Coupon{c}}
	out := Estimate(s, p, 1, 10)
	if len(out.Periods) != 3 || out.Lowest == nil || out.Lowest.Months != 12 || out.Lowest.Monthly != 1200 || out.Lowest.Total != 14400 {
		t.Fatal(out)
	}
	a := out.Periods[0]
	if a.Months != 1 || a.Total != 1420 || a.Member != 180 || a.Activity != 200 || a.Coupon != 200 || a.Campaign != "夏日" {
		t.Fatal(a)
	}
	p.Offer = out
	q, e := Build(s, p, api.Cart{Plan: "new", Months: 1, Action: "purchase"}, 10)
	if e != nil || q.Final != 1020 || q.Payable != 520 || q.Credit != 400 || q.Member != a.Member || q.Coupon != a.Coupon {
		t.Fatal(q, e)
	}
	campaign.AllowCoupon = false
	// Coupon alone saves 400, campaign plus member saves 380.
	if a = Estimate(s, p, 1, 10).Periods[0]; a.Total != 1600 || a.Campaign != "" || a.Coupon != 200 {
		t.Fatal(a)
	}
	s.Policy.Surplus = "cap"
	s.Change.Current = 3000
	if a = Estimate(s, p, 1, 10).Periods[0]; a.Coupon != 0 || a.Total != 1620 {
		t.Fatal(a)
	}
	if out = Estimate(s, p, 3, 10); len(out.Periods) != 0 || out.Blocked != "remove_devices_first" {
		t.Fatal(out)
	}
	if a = Estimate(s, p, 1, 62).Periods[0]; a.Total != 1800 || a.Coupon != 0 || a.Campaign != "" {
		t.Fatal(a)
	}
}
func TestEstimateExactRatiosAndTies(t *testing.T) {
	p := api.CatalogItem{Product: api.Product{Plan: "new", Visible: true}}
	for _, c := range []struct {
		prices    []api.Price
		lead, low int
		monthly   int64
	}{
		{[]api.Price{{Months: 12, Amount: 1201}, {Months: 3, Amount: 301}}, 3, 12, 100},
		{[]api.Price{{Months: 12, Amount: 1204}, {Months: 3, Amount: 301}}, 3, 3, 100},
		{[]api.Price{{Months: 4, Amount: 402}}, 4, 4, 101},
		{[]api.Price{{Months: 1, Amount: 100}, {Months: 12, Amount: 1200}}, 1, 0, 0},
		{[]api.Price{{Months: 0, Amount: 100}}, 0, 0, 0},
	} {
		p.Prices = c.prices
		x := Estimate(Status{}, p, 0, 10)
		if c.lead == 0 {
			if len(x.Periods) > 0 || x.Blocked == "" {
				t.Fatal(x)
			}
			continue
		}
		if x.Periods[0].Months != c.lead || c.low == 0 && x.Lowest != nil || c.low != 0 && (x.Lowest == nil || x.Lowest.Months != c.low || x.Lowest.Monthly != c.monthly) {
			t.Fatal(x)
		}
	}
}
