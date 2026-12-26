package control_test

import (
	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/client"
	"testing"
	"time"
)

const promotionsURL = "/v1/admin/promotions"

func (x *saleFixture) savePromotion(v api.Promotion) api.Promotion {
	x.t.Helper()
	var got api.Promotion
	must(x.t, x.admin.Do(x.t.Context(), "POST", promotionsURL, v, &got))
	return got
}
func promotion() api.Promotion {
	now := time.Now().Unix()
	return api.Promotion{Enabled: true, Priority: 5, PerUser: 1, ShowHome: true, Notify: true, Summary: "monthly", Campaign: api.Campaign{Name: "买月卡赠时长", From: now - 10, Until: now + 3600, Discount: api.Discount{Type: "percent", Value: 1000}, AllowMember: true, AllowCoupon: true}, Scope: api.OfferScope{Plans: []string{"silver"}, Periods: []int{1}}, Bonus: api.Bonus{Days: 3, Bytes: 80}}
}
func (x *saleFixture) estimate(plan string) api.PeriodEstimate {
	x.t.Helper()
	var items []api.CatalogItem
	must(x.t, x.user.Do(x.t.Context(), "GET", "/v1/store", nil, &items))
	for _, p := range items {
		if p.Plan == plan {
			return p.Offer.Periods[0]
		}
	}
	x.t.Fatalf("missing %s", plan)
	return api.PeriodEstimate{}
}
func TestMarketingPromotions(t *testing.T) {
	ctx := t.Context()
	x := sale(t)
	x.adminPost("benefits", api.Benefits{Email: mail, MemberBP: 1000})
	x.adminPost("coupons", api.Award{Email: mail, Coupon: api.Coupon{ID: "save", Title: "立减", Stackable: true, Discount: api.Discount{Type: "amount", Value: 100}, Until: time.Now().Unix() + 3600}})
	r := x.savePromotion(promotion())
	p := x.estimate("silver")
	q, req := x.prepare("silver", 1, "one")
	expect(t, p.Bonus != nil && p.Bonus.Bytes == 80 && p.ShowHome && p.Banner == r.Summary && p.Until == r.Until && p.Total == 2330 && p.Total == q.Final && q.PromotionID == r.ID && q.PromotionRevision == 1, "catalog %+v %+v", p, q)
	hold := x.place(req)
	expect(t, x.estimate("silver").Bonus == nil, "participation not held")
	must(t, x.user.Do(ctx, "POST", "/v1/orders/"+hold.ID+"/cancel", nil, nil))
	expect(t, x.estimate("silver").Bonus != nil, "cancellation did not release")
	q, req = x.prepare("silver", 1, "two")
	stale := r
	r.Priority++
	r = x.savePromotion(r)
	expect(t, x.admin.Do(ctx, "POST", promotionsURL, stale, nil) != nil, "stale change")
	expect(t, x.user.Do(ctx, "POST", "/v1/orders", req, nil) != nil, "stale promotion")
	q, req = x.prepare("silver", 1, "three")
	o := x.place(req)
	r.Enabled = false
	r.Bonus = api.Bonus{Days: 10}
	r = x.savePromotion(r)
	done := x.pay(o)
	var a api.Account
	must(t, x.user.Do(ctx, "GET", "/v1/account", nil, &a))
	expect(t, a.Quota == 380 && a.Expires == done.ServiceUntil && a.Expires >= q.EstimatedUntil && a.Expires-q.EstimatedUntil <= 20, "reward not frozen %+v %+v", a, q)
	var end int64
	must(t, x.db.QueryRow(ctx, "SELECT max(ends) FROM order_periods WHERE order_id=$1", o.ID).Scan(&end))
	expect(t, a.Expires-end == 3*86400, "gift affected credit")
	r.Enabled = true
	x.savePromotion(r)
	expect(t, x.estimate("silver").Bonus == nil, "participation leak")
	var list []api.PromotionRow
	must(t, x.admin.Do(ctx, "GET", promotionsURL, nil, &list))
	expect(t, len(list) == 1 && list[0].Participants == 1 && list[0].Paid == 1 && list[0].Pending == 0 && list[0].Net == 2330 && list[0].Discounted == 300, "bad promo totals %+v", list)
}
func TestMarketingAudience(t *testing.T) {
	ctx := t.Context()
	x := sale(t)
	x.purchase("silver", 1, "prev")
	guest := client.Client{Base: x.user.Base, HTTP: x.user.HTTP}
	var listed []api.PublicPlan
	p := promotion()
	p.Discount = api.Discount{Type: "gift"}
	p.Scope = api.OfferScope{Audience: "active", UpgradeOnly: true}
	r := x.savePromotion(p)
	expect(t, x.estimate("gold").Bonus != nil && x.estimate("bronze").Bonus == nil, "upgrade targeting")
	q, _ := x.prepare("gold", 1, "up")
	expect(t, q.PromotionID == r.ID, "upgrade absent %+v", q)
	must(t, guest.Do(ctx, "GET", "/v1/public/store", nil, &listed))
	for _, v := range listed {
		expect(t, v.Offer.Periods[0].Bonus == nil, "leaked private offer")
	}
	r.Scope = api.OfferScope{}
	x.savePromotion(r)
	must(t, guest.Do(ctx, "GET", "/v1/public/store", nil, &listed))
	for _, v := range listed {
		expect(t, v.Offer.Periods[0].Bonus != nil, "public offer missing")
	}
	r = promotion()
	r.Bonus.Days = -1
	expect(t, x.admin.Do(ctx, "POST", promotionsURL, r, nil) != nil, "negative reward")
	r = promotion()
	r.Scope = api.OfferScope{Plans: []string{"bad-id"}}
	expect(t, x.admin.Do(ctx, "POST", promotionsURL, r, nil) != nil, "unknown plan")
}
