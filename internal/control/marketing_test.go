package control_test

import (
	"fastcat.local/platform/api"
	"testing"
	"time"
)

func TestMarketingTrial(t *testing.T) {
	ctx := t.Context()
	x := sale(t)
	x.purchase("silver", 1, "prior")
	x.used(120)
	x.adminPost("coupons", api.Award{Email: mail, Coupon: api.Coupon{ID: "once", Title: "upgrade", Kinds: []string{"change"}, Discount: api.Discount{Type: "amount", Value: 100}, Until: time.Now().Unix() + 3600}})
	q, req := x.prepare("gold", 1, "switch")
	inp := api.QuotePreview{Email: mail, Cart: req.Cart}
	var got api.Quote
	operator, _ := x.staffAccount(t, "promo", "operator")
	must(t, operator.Do(ctx, "POST", "/v1/admin/marketing/quote", inp, &got))
	expect(t, got.Credit == q.Credit && got.Final == q.Final && got.Payable == q.Payable && got.Coupon == 100 && got.CouponTitle == "upgrade" && got.CouponID == "" && got.Version == "" && got.ValidUntil == 0, "preview %+v", got)
	support, _ := x.staffAccount(t, "desk", "support")
	expect(t, support.Do(ctx, "POST", "/v1/admin/marketing/quote", inp, nil) != nil, "preview leaked")
	const trial = "/v1/admin/marketing/trial"
	var details struct {
		Quote   api.Quote
		Options []struct{ ID, Reason string }
	}
	must(t, operator.Do(ctx, "POST", trial, inp, &details))
	expect(t, details.Quote.Credit == q.Credit && details.Quote.Version == "" && details.Quote.ValidUntil == 0 && details.Quote.Payable == q.Payable && len(details.Options) == 1 && details.Options[0].Reason == "", "trial %+v", details)
	expect(t, support.Do(ctx, "POST", trial, inp, nil) != nil, "trial leaked to support")
	inp.Cart.Coupon = details.Options[0].ID
	must(t, operator.Do(ctx, "POST", trial, inp, &details))
	expect(t, details.Quote.Coupon == 100, "specific coupon not applied")
	x.place(req)
	inp.Cart.Coupon = ""
	must(t, operator.Do(ctx, "POST", trial, inp, &details))
	expect(t, len(details.Options) == 1 && details.Options[0].Reason != "" && details.Quote.Coupon == 0, "reserved coupon %+v", details)
}
func TestMarketingCarry(t *testing.T) {
	x := sale(t)
	ctx := t.Context()
	x.purchase("silver", 12, "year")
	var a api.Account
	read := func() { must(t, x.user.Do(ctx, "GET", "/v1/account", nil, &a)) }
	read()
	_, e := x.db.Exec(ctx, "UPDATE accounts SET used=380,bonus_bytes=200 WHERE email=$1", mail)
	must(t, e)
	read()
	expect(t, a.Quota == 500 && a.Used == 380, "incorrect bonus quota %+v", a)
	must(t, x.svc.Maintain(ctx, a.ResetAt+1))
	read()
	expect(t, a.Quota == 420 && a.Used == 0, "bonus was lost or regenerated %+v", a)
	must(t, x.svc.Maintain(ctx, a.ResetAt+1))
	read()
	expect(t, a.Quota == 420, "unused pack lost")
}

func TestMarketingBonusOnce(t *testing.T) {
	x := sale(t)
	ctx := t.Context()
	x.purchase("silver", 1, "term")
	var a api.Account
	read := func() { must(t, x.user.Do(ctx, "GET", "/v1/account", nil, &a)) }
	read()
	until := a.Expires
	concurrent(t, 4, func() error { return x.svc.GrantForTest(ctx, a.ID, "first", api.Bonus{Days: 2, Bytes: 100}) })
	read()
	expect(t, a.Expires == until+2*86400 && a.Quota == 400, "duplicate benefit %+v", a)
	_, req := x.prepare("silver", 1, "pending")
	held := x.place(req)
	must(t, x.svc.GrantForTest(ctx, a.ID, "second", api.Bonus{Days: 5}))
	read()
	expect(t, a.Expires == until+2*86400, "modified pending renewal")
	must(t, x.user.Do(ctx, "POST", "/v1/orders/"+held.ID+"/cancel", nil, nil))
	read()
	expect(t, a.Expires == until+7*86400, "pending reward lost")
}
