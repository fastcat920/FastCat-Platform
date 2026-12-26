package pricing

import (
	"fastcat.local/platform/api"
	"testing"
)

func TestMarketingCombination(t *testing.T) {
	const now = 1000000
	p := api.CatalogItem{Product: api.Product{Plan: "gold", Level: 3, Visible: true, Prices: []api.Price{{Months: 1, Amount: 10000}}}}
	s := Status{Account: "x", Purchased: true, Plan: "silver", Level: 1, Expires: now + 300, MemberBP: 1000}
	c := api.Cart{Plan: "gold", Months: 1, Action: "purchase"}
	scope := api.OfferScope{Plans: []string{"gold"}, Periods: []int{1}, Kinds: []string{"change"}, Audience: "active", UpgradeOnly: true, Minimum: 10000}
	r := api.Promotion{ID: 1, Revision: 2, Campaign: api.Campaign{Name: "upgrade", From: now, Until: now + 10, Discount: api.Discount{Type: "percent", Value: 2000}, AllowMember: true, AllowCoupon: true}, Scope: scope, Enabled: true, Bonus: api.Bonus{Days: 5}}
	other := r
	other.ID = 2
	other.Discount.Value = 3000
	other.AllowMember = false
	other.AllowCoupon = false
	s.Promotions = []api.Promotion{other, r}
	s.Coupons = []api.Coupon{{ID: "ticket", Title: "coupon", Plans: []string{"gold"}, Kinds: []string{"change"}, Stackable: true, Discount: api.Discount{Type: "amount", Value: 500}, Until: now + 10}}
	q, e := Build(s, p, c, now)
	if e != nil || q.PromotionID != 1 || q.Coupon != 500 || q.Member != 800 || q.Final != 6700 || q.Bonus == nil || q.Bonus.Days != 5 || Estimate(s, p, 0, now).Periods[0].Total != q.Final {
		t.Fatalf("wrong best combination %+v %v", q, e)
	}
	s.Coupons[0].NoCampaign = true
	q, e = Build(s, p, c, now)
	if e != nil || q.PromotionID != 2 || q.Coupon != 0 || q.Final != 7000 {
		t.Fatal(q, e)
	}
	q, e = Build(s, p, c, now+10)
	if e != nil || q.Final != 9000 || q.PromotionID != 0 {
		t.Fatal("boundary", q, e)
	}
	s.Level = 3
	if Matches(s, scope, p.Product, c, 10000, now) || ValidScope(api.OfferScope{Kinds: []string{"unknown"}}) {
		t.Fatal("invalid target")
	}
}
