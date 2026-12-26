package control_test

import (
	"fastcat.local/platform/api"
	"testing"
	"time"
)

func (x *saleFixture) snapshotMarketing() api.WebOverview {
	x.t.Helper()
	var v api.WebOverview
	must(x.t, x.user.Do(x.t.Context(), "GET", "/v1/client/overview", nil, &v))
	return v
}
func TestMarketingInbox(t *testing.T) {
	x := sale(t)
	ctx := t.Context()
	version := func() string {
		var v struct{ Version string }
		must(t, x.user.Do(ctx, "GET", "/v1/marketing/version", nil, &v))
		return v.Version
	}
	check := version()
	expect(t, len(check) == 64 && x.snapshotMarketing().Marketing.Version == check, "unstable digest")
	campaign := x.savePromotion(promotion())
	expect(t, check != version(), "campaign publication not visible")
	inbox := x.snapshotMarketing().Marketing
	expect(t, len(inbox.Items) == 1 && inbox.Unread == 1 && inbox.Items[0].Target == "store" && inbox.Items[0].Body == campaign.Summary, "missing promotion %+v", inbox)
	x.snapshotMarketing()
	var count int
	must(t, x.db.QueryRow(ctx, "SELECT count(*) FROM marketing_events WHERE topic='promotion'").Scan(&count))
	expect(t, count == 1, "duplicate notice")
	other := x.sponsor(api.ReferralOptions{})
	read := api.MarketingRead{IDs: []int64{inbox.Items[0].ID}}
	must(t, other.Do(ctx, "POST", "/v1/marketing/read", read, nil))
	expect(t, x.snapshotMarketing().Marketing.Unread == 1, "different customer marked as read")
	prior := version()
	for range 2 {
		must(t, x.user.Do(ctx, "POST", "/v1/marketing/read", read, nil))
	}
	next := x.snapshotMarketing().Marketing
	expect(t, version() != prior && next.Unread == 0 && next.Items[0].Read, "read state %+v", next)
	campaign.Enabled = false
	x.savePromotion(campaign)
	expect(t, len(x.snapshotMarketing().Marketing.Items) == 0, "paused campaign visible")
	campaign = promotion()
	campaign.Scope.Kinds = []string{"renew"}
	x.savePromotion(campaign)
	expect(t, len(x.snapshotMarketing().Marketing.Items) == 0, "misdirected campaign")
}
func TestMarketingCouponDestinations(t *testing.T) {
	x := sale(t)
	ctx := t.Context()
	v := template("code")
	v.Code = "BENEFIT"
	x.saveTemplate(v)
	prev := x.snapshotMarketing().Marketing.Version
	req := api.CouponClaim{Code: "benefit", Key: "claim"}
	must(t, x.user.Do(ctx, "POST", "/v1/coupons/claim", req, nil))
	m := x.snapshotMarketing()
	expect(t, m.Marketing.Version != prev && m.Marketing.Unread == 1 && len(m.Coupons) == 1, "snapshot")
	c := m.Coupons[0]
	expect(t, len(c.Options) == 1 && c.Options[0].Months == 1 && c.Options[0].Plan == "silver", "coupon destination %+v", c)
	_, e := x.db.Exec(ctx, `UPDATE coupons SET data=data||jsonb_build_object('until',$1::bigint,'from',$2::bigint) WHERE id=$3`, time.Now().Unix()+2000, time.Now().Unix()-86400, c.ID)
	must(t, e)
	expect(t, x.snapshotMarketing().Marketing.Unread == 2, "expiry reminder")
	x.purchase("silver", 1, "new")
	m = x.snapshotMarketing()
	expect(t, m.Marketing.Unread == 1 && m.Coupons[0].State == "used" && len(m.Coupons[0].Options) == 0, "stale coupon")
	v = template("code")
	v.Offer.Kinds = []string{"first"}
	v.Code = "NEWUSER"
	x.saveTemplate(v)
	must(t, x.user.Do(ctx, "POST", "/v1/coupons/claim", api.CouponClaim{Code: v.Code, Key: "late"}, nil))
	var blocked int
	for _, c := range x.snapshotMarketing().Coupons {
		if c.State == "available" && c.Blocked != "" {
			blocked++
		}
	}
	expect(t, blocked == 1, "first-only restriction")
}
