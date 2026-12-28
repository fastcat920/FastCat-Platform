package pricing

import (
	"fastcat.local/platform/api"
	"testing"
)

func TestQuoteMatrix(t *testing.T) {
	s := Status{Account: "a", Balance: 400, MemberBP: 1000}
	p := api.CatalogItem{Product: api.Product{Plan: "basic", Visible: true, Renewable: true, Prices: []api.Price{{Months: 1, Amount: 1900}, {Months: 3, Amount: 5130}, {Months: 12, Amount: 15960}, {Months: 0, Amount: 900}}}}
	c := api.Coupon{ID: "new", Title: "新人", FirstOnly: true, Until: 1000, Discount: api.Discount{Type: "percent", Value: 1000}}
	a := api.Campaign{Name: "限时", From: 50, Until: 500, Discount: api.Discount{Type: "percent", Value: 2000}}
	ask := api.Cart{Plan: "basic", Months: 1, Action: "purchase"}
	check := func(act, coupon, vip, net, pay int64) api.Quote {
		t.Helper()
		q, e := Build(s, p, ask, 100)
		if e != nil || q.Activity != act || q.Coupon != coupon || q.Member != vip || q.Final != net || q.Payable != pay || q.Original != q.Final+q.Activity+q.Coupon+q.Member || q.Final != q.Balance+q.Payable {
			t.Fatalf("price mismatch %+v %v", q, e)
		}
		return q
	}
	q := check(0, 0, 190, 1710, 1310)
	if q.DiscountBP != 1000 {
		t.Fatal(q)
	}
	s.Coupons = []api.Coupon{c}
	check(0, 0, 190, 1710, 1310)
	s.Coupons[0].Stackable = true
	check(0, 171, 190, 1539, 1139)
	p.Prices[0].Campaign = &a
	check(380, 0, 0, 1520, 1120)
	a.AllowMember = true
	check(380, 0, 152, 1368, 968)
	a.AllowCoupon = true
	check(380, 137, 152, 1231, 831)
	a.AllowMember = false
	a.Discount.Value = 100
	check(0, 171, 190, 1539, 1139)
	s.Coupons[0].Minimum = 1900
	ask.Coupon = "new"
	check(0, 171, 190, 1539, 1139)
	s.Coupons[0].Minimum = 0
	a.AllowMember = true
	a.Discount.Value = 2000
	ask.Coupon = "-"
	check(380, 0, 152, 1368, 968)
	ask.Coupon = ""
	s.Purchased = true
	check(380, 0, 152, 1368, 968)
	ask.Coupon = "new"
	if _, e := Build(s, p, ask, 100); e != Ineligible {
		t.Fatal(e)
	}
	s.MemberBP = 0
	ask.Coupon = ""
	ask.Months = 12
	annual := check(0, 0, 0, 15960, 15560)
	if annual.Monthly != 1330 || annual.DiscountBP != 3000 {
		t.Fatal(annual)
	}
	s.Balance = 50000
	paid := check(0, 0, 0, 15960, 0)
	if paid.DiscountBP != 3000 || annual.Version == paid.Version {
		t.Fatal(paid)
	}
	p.Visible = false
	if _, e := Build(s, p, ask, 100); e != Unavailable {
		t.Fatal(e)
	}
	s.Plan = p.Plan
	s.Expires = 10000
	check(0, 0, 0, 15960, 0)
	ask.Action = "reset"
	ask.Months = 0
	if _, e := Build(s, p, ask, 100); e != Unavailable {
		t.Fatal("legacy reset price accepted", e)
	}
	c.FirstOnly = false
	s.Coupons = []api.Coupon{c}
	options := CouponOptions(s, p, 100)[c.ID]
	if len(options) == 0 {
		t.Fatal("no subscription periods for a valid coupon")
	}
	for _, option := range options {
		if option.Months <= 0 {
			t.Fatal("legacy reset offered as a coupon option", option)
		}
	}
	s.Expires = 99
	if _, e := Build(s, p, ask, 100); e != Unavailable {
		t.Fatal(e)
	}
}
func TestCentRounding(t *testing.T) {
	d := api.Discount{Type: "percent", Value: 5000}
	if savings(101, d, true) != 50 || savings(101, d, false) != 51 {
		t.Fatal("cent rounding")
	}
	for value := int64(1); value < 900; value += 11 {
		for rate := int64(0); rate <= 10000; rate += 100 {
			if got := Rate(value, rate); got < 0 || got > value {
				t.Fatal(value, rate)
			}
		}
	}
}

func TestPurchaseTypes(t *testing.T) {
	product := api.CatalogItem{Product: api.Product{Plan: "alpha", Visible: true, Renewable: true, Prices: []api.Price{{Months: 1, Amount: 1200}, {Months: 0, Amount: 200}}}}
	for _, v := range []struct {
		plan         string
		expires      int64
		prior        bool
		action, kind string
		months       int
	}{
		{"beta", 200, false, "purchase", "first", 1}, {"alpha", 200, false, "purchase", "first", 1},
		{"alpha", 100, true, "purchase", "new", 1}, {"beta", 99, true, "purchase", "new", 1},
		{"alpha", 101, true, "purchase", "renew", 1}, {"beta", 101, true, "purchase", "change", 1},
	} {
		s := Status{Account: "a", Plan: v.plan, Expires: v.expires, Purchased: v.prior, Balance: 2000, Coupons: []api.Coupon{{ID: "c", Title: "新人", FirstOnly: true, Until: 300, Discount: api.Discount{Type: "amount", Value: 10}}}}
		q, e := Build(s, product, api.Cart{Plan: "alpha", Action: v.action, Months: v.months}, 100)
		if e != nil || q.Kind != v.kind || (q.CouponID != "") != (v.kind == "first") {
			t.Fatalf("%+v %+v %v", v, q, e)
		}
	}
}

func TestCreditCapDoesNotBurnAutomaticCoupon(t *testing.T) {
	p := api.CatalogItem{Product: api.Product{Plan: "alpha", Visible: true, Prices: []api.Price{{Months: 1, Amount: 1200}}}}
	s := Status{Account: "user", Plan: "beta", Purchased: true, Expires: 500, Change: &api.ChangeDetail{Current: 1800}, Policy: &api.OrderPolicy{AllowChange: true, Credit: true, Surplus: "cap"}, Coupons: []api.Coupon{{ID: "unused", Title: "save", Stackable: true, Discount: api.Discount{Type: "amount", Value: 100}, Until: 600}}}
	cart := api.Cart{Plan: "alpha", Action: "purchase", Months: 1}
	q, err := Build(s, p, cart, 100)
	if err != nil || q.CouponID != "" || q.Credit != 1200 || q.Change.Forfeited != 600 {
		t.Fatal(err, q)
	}
	s.Policy.Surplus = "wallet"
	q, err = Build(s, p, cart, 100)
	if err != nil || q.CouponID != "unused" || q.Credit != 1100 || q.Returned != 700 {
		t.Fatal(err, q)
	}
}
