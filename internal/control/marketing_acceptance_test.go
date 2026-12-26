package control_test

import (
	"testing"
	"time"

	"fastcat.local/platform/api"
)

// Check all four marketing features on the same order. The customer price,
// campaign turnover, payment-channel cash and commission base are distinct.
func TestMarketingCheckoutToReconciliation(t *testing.T) {
	ctx := t.Context()
	x := sale(t)
	now := time.Now().Unix()
	owner := x.sponsor(api.ReferralOptions{DelayDays: 1, Inviter: api.Bonus{Days: 2}, Invitee: api.Bonus{Days: 4}})
	x.adminPost("benefits", api.Benefits{Email: mail, MemberBP: 1000})
	c := template("code")
	c.Offer.Stackable = true
	c.Offer.Discount = api.Discount{Type: "amount", Value: 100}
	x.saveTemplate(c)
	promo := x.savePromotion(promotion())
	_, cards := x.giftCards("wallet", 1, api.GiftOffer{Kind: "balance", Amount: 330})
	_, redeem := x.giftPreview(x.user, cards[0])
	for range 2 {
		must(t, x.user.Do(ctx, "POST", "/v1/coupons/claim", api.CouponClaim{Code: c.Code, Key: "one"}, nil))
		must(t, x.user.Do(ctx, "POST", giftRedeemURL, redeem, nil))
	}
	oneCoupon := func(state string) {
		t.Helper()
		a := x.walletCoupons()
		expect(t, len(a) == 1 && a[0].State == state, "expected one %s coupon, got %+v", state, a)
	}
	oneCoupon("available")
	expect(t, referralWallet(t, x.user).Balance == 330, "gift credited twice")
	card := x.estimate("silver")
	q, req := x.prepare("silver", 1, "bundle")
	expect(t, card.Total == 2330 && q.Final == card.Total && q.Original == 3000 && q.Activity == 300 && q.Member == 270 && q.Coupon == 100 && q.PromotionID == promo.ID, "estimate and quote %+v %+v", card, q)
	expect(t, q.Balance == 330 && q.Reused == 330 && q.Payable == 2000, "cash due %+v", q)
	hold := x.place(req)
	expect(t, hold.State == "pending" && x.place(req).ID == hold.ID, "duplicate reservation")
	oneCoupon("reserved")
	o := x.pay(hold)
	expect(t, x.pay(hold).ID == o.ID, "duplicate settlement")
	oneCoupon("used")
	w := referralWallet(t, owner)
	expect(t, w.Pending == 200 && w.Commission == 0, "gift balance earned commission %+v", w)
	a := x.account()
	expect(t, a.Quota == 380 && a.Expires == o.ServiceUntil, "unexpected campaign benefit %+v", a)
	for range 2 {
		x.refundReward(o, 500, "partial")
	}
	for range 2 {
		must(t, x.svc.Maintain(ctx, time.Now().Unix()+86400+3))
		must(t, x.svc.Migrate(ctx))
	}
	w = referralWallet(t, owner)
	a = x.account()
	expect(t, w.Pending == 0 && w.Commission == 150, "commission after refund %+v", w)
	expect(t, a.Quota == 380 && a.Expires == o.ServiceUntil+4*86400, "benefit replay %+v", a)
	expect(t, referralWallet(t, x.user).Balance == 0, "wallet not settled")
	oneCoupon("used")
	var totals []api.PromotionRow
	must(t, x.admin.Do(ctx, "GET", promotionsURL, nil, &totals))
	expect(t, len(totals) == 1 && totals[0].Net == 1830 && totals[0].Paid == 1 && totals[0].Participants == 1 && totals[0].Discounted == 300, "promotion totals %+v", totals)
	var rep api.Reconciliation
	statement := api.CashStatement{From: now - 60, Until: time.Now().Unix() + 300, Currency: "CNY", Entries: []api.CashRow{
		{Kind: "payment", Reference: "pay-" + o.Number, Order: o.ID, Amount: 2000},
		{Kind: "refund", Reference: "partial", Order: o.ID, Amount: 500},
	}}
	must(t, x.admin.Do(ctx, "POST", "/v1/admin/reconcile", statement, &rep))
	expect(t, rep.Matched == 2 && rep.Reported == 1500 && rep.Differences == 0 && rep.LedgerErrors == 0 && rep.PendingReviews == 1, "reconciliation %+v", rep)
}
