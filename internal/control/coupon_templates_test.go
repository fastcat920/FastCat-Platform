package control_test

import (
	"fastcat.local/platform/api"
	"fmt"
	"testing"
	"time"
)

const templateURL = "/v1/admin/coupon-templates"

func template(kind string) api.CouponTemplate {
	t := api.CouponTemplate{Trigger: kind, Enabled: true, Days: 30, PerUser: 1, Offer: api.Coupon{Title: "续费立减", Discount: api.Discount{Type: "amount", Value: 450}, Plans: []string{"silver"}, Periods: []int{1}, Kinds: []string{"first", "renew"}}}
	switch kind {
	case "code":
		t.Code = "CATPRO"
	case "before", "after":
		t.OffsetDays = 2
	}
	return t
}
func (x *saleFixture) saveTemplate(t api.CouponTemplate) api.CouponTemplate {
	x.t.Helper()
	var saved api.CouponTemplate
	must(x.t, x.admin.Do(x.t.Context(), "POST", templateURL, t, &saved))
	return saved
}
func (x *saleFixture) walletCoupons() []api.WalletCoupon {
	x.t.Helper()
	var a []api.WalletCoupon
	must(x.t, x.user.Do(x.t.Context(), "GET", "/v1/coupons", nil, &a))
	return a
}
func (x *saleFixture) issueCoupon(v api.CouponTemplate, key string) error {
	x.t.Helper()
	batch := api.CouponBatch{Key: key, TemplateID: v.ID, Revision: v.Revision, Scope: "emails", Emails: []string{mail}, Offer: v.Offer}
	var review api.BatchReview
	if err := x.admin.Do(x.t.Context(), "POST", "/v1/admin/campaigns/preview", batch, &review); err != nil {
		return err
	}
	approval := api.BatchApproval{Batch: batch, Review: review}
	return x.admin.Do(x.t.Context(), "POST", "/v1/admin/campaigns/issue", approval, nil)
}
func TestMarketingCouponClaims(t *testing.T) {
	x := sale(t)
	ctx := t.Context()
	expect(t, x.admin.Do(ctx, "POST", templateURL, template("code"), nil) != nil, "retired code template accepted")
	expect(t, x.user.Do(ctx, "POST", "/v1/coupons/claim", map[string]string{"code": "CATPRO", "key": "legacy"}, nil) != nil, "retired code claim accepted")
	v := template("manual")
	v.Limit = 2
	v.PerUser = 5
	v = x.saveTemplate(v)
	claim := func(k string) error { return x.issueCoupon(v, k) }
	must(t, claim("one"))
	results := make(chan error, 6)
	for i := range 6 {
		go func() { results <- claim(fmt.Sprint("next", i)) }()
	}
	var ok int
	for range 6 {
		if <-results == nil {
			ok++
		}
	}
	expect(t, ok == 1 && len(x.walletCoupons()) == 2, "over-issue %d", ok)
	var rows []api.CouponTemplateRow
	must(t, x.admin.Do(ctx, "GET", templateURL, nil, &rows))
	expect(t, len(rows) == 1 && rows[0].Issued == 2 && rows[0].Revocable == 2, "counts %+v", rows)
	v.Enabled = false
	v.Offer.Title = "v2"
	old := v
	v = x.saveTemplate(v)
	expect(t, x.admin.Do(ctx, "POST", templateURL, old, nil) != nil, "stale config")
	expect(t, claim("off") != nil, "disabled")
	q, req := x.prepare("silver", 1, "reserve")
	expect(t, q.Coupon == 450 && q.CouponTitle == "续费立减", "changed existing coupons %+v", q)
	var impact struct {
		Revocable, Holders, Held int
		Scope                    string
	}
	ref := api.TemplateRef{ID: v.ID, Revision: v.Revision}
	must(t, x.admin.Do(ctx, "POST", templateURL+"/impact", ref, &impact))
	expect(t, impact.Revocable == 2 && impact.Holders == 1 && impact.Scope != "", "impact %+v", impact)
	o := x.place(req)
	revoke := func() error {
		return x.admin.Do(ctx, "POST", templateURL+"/revoke", map[string]any{"id": v.ID, "revision": v.Revision, "scope": impact.Scope}, nil)
	}
	expect(t, revoke() != nil, "stale revocation")
	must(t, x.admin.Do(ctx, "POST", templateURL+"/impact", ref, &impact))
	expect(t, impact.Revocable == 1 && impact.Held == 1, "reserved %+v", impact)
	must(t, revoke())
	x.pay(o)
	var states = map[string]int{}
	for _, c := range x.walletCoupons() {
		states[c.State]++
	}
	expect(t, states["used"] == 1 && states["void"] == 1, "revoked held or kept unused: %v", states)
	q, _ = x.prepare("silver", 1, "after")
	expect(t, q.CouponID == "", "void coupon quoted")
	x.adminPost("marketing", map[string]any{"view": "coupons", "kind": fmt.Sprint(v.ID)})
}
func TestMarketingRetiredCode(t *testing.T) {
	x := sale(t)
	ctx := t.Context()
	v := x.saveTemplate(template("manual"))
	must(t, x.issueCoupon(v, "issued"))
	// Simulate an enabled template left by a server from before retirement.
	_, err := x.db.Exec(ctx, "UPDATE coupon_templates SET config=$1 WHERE id=$2", template("code"), v.ID)
	must(t, err)
	var rows []api.CouponTemplateRow
	must(t, x.admin.Do(ctx, "GET", templateURL, nil, &rows))
	expect(t, len(rows) == 1 && !rows[0].Enabled && rows[0].Code == "" && rows[0].Revocable == 1, "retired template")
	expect(t, x.admin.Do(ctx, "POST", templateURL, v, nil) != nil, "reactivated legacy template")
	q, _ := x.prepare("silver", 1, "legacy")
	expect(t, q.Coupon == 450, "issued coupon lost")
	ref := api.TemplateRef{ID: v.ID, Revision: v.Revision}
	var impact struct{ Scope string }
	must(t, x.admin.Do(ctx, "POST", templateURL+"/impact", ref, &impact))
	must(t, x.admin.Do(ctx, "POST", templateURL+"/revoke", map[string]any{"id": v.ID, "revision": v.Revision, "scope": impact.Scope}, nil))
	expect(t, x.walletCoupons()[0].State == "void", "legacy coupon not revoked")
}

func TestMarketingCouponBatch(t *testing.T) {
	x := sale(t)
	ctx := t.Context()
	v := x.saveTemplate(template("manual"))
	b := api.CouponBatch{Key: "first", TemplateID: v.ID, Revision: v.Revision, Scope: "emails", Emails: []string{mail}, Offer: v.Offer}
	var r api.BatchReview
	preview := func() error { return x.admin.Do(ctx, "POST", "/v1/admin/campaigns/preview", b, &r) }
	b.Offer.Discount.Value = 2400
	expect(t, preview() != nil, "template forgery")
	b.Offer = v.Offer
	must(t, preview())
	a := api.BatchApproval{Batch: b, Review: r}
	x.adminPost("campaigns/issue", a)
	x.adminPost("campaigns/issue", a)
	list := x.walletCoupons()
	expect(t, len(list) == 1 && list[0].Until-list[0].From == 86400*30, "validity %+v", list)
	b.Key = "next"
	expect(t, preview() != nil, "exceeded limit")
}
func TestMarketingCouponTriggers(t *testing.T) {
	x := sale(t)
	ctx := t.Context()
	for _, name := range []string{"before", "after", "signup", "first"} {
		v := template(name)
		v.Offer.Title = name
		v.PerUser = 3
		x.saveTemplate(v)
	}
	_, e := x.db.Exec(ctx, "UPDATE accounts SET expires=1 WHERE email=$1", mail)
	must(t, e)
	now := time.Now().Unix()
	must(t, x.svc.Maintain(ctx, now))
	expect(t, len(x.walletCoupons()) == 0, "historical mass issue")
	o := x.purchase("silver", 1, "first")
	expect(t, len(x.walletCoupons()) == 1, "first purchase")
	for _, day := range []int64{-2, -1, 0, 1, 2, 3} {
		must(t, x.svc.Maintain(ctx, o.ServiceUntil+day*86400))
	}
	counts := map[string]int{}
	for _, c := range x.walletCoupons() {
		counts[c.Title]++
	}
	expect(t, counts["first"] == 1 && counts["before"] == 1 && counts["after"] == 1, "trigger counts %+v", counts)
	c := x.device(t)
	x.svc.SignupPlan = "test"
	must(t, c.Do(ctx, "POST", "/v1/auth/register", api.Signup{Email: "other@example.invalid", Password: pass}, nil))
	var n int
	must(t, x.db.QueryRow(ctx, `SELECT count(*) FROM coupons c JOIN accounts a ON a.id=c.account_id WHERE a.email='other@example.invalid' AND source='signup'`).Scan(&n))
	expect(t, n == 1, "registration trigger")
}
