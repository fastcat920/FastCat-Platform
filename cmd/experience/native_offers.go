package main

import (
	"context"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/client"
)

// This fixture is only enabled by the disposable, loopback-only test server.
// It never modifies the base monthly price used by native connection checks.
func nativeOffers(ctx context.Context, admin client.Client) (string, error) {
	now := time.Now().Unix()
	announcement := map[string]any{"id": "lab-news", "title": "测试公告", "body": "FastCat announcement preview", "policy": map[string]any{"level": "important", "app": true, "minBuild": 1, "minVersion": "0.1.0"}}
	if err := admin.Do(ctx, "POST", "/v1/admin/announcements", map[string]any{"action": "publish", "article": announcement}, nil); err != nil {
		return "", err
	}
	promotion := api.Promotion{
		Enabled: true, ShowHome: true, Notify: true, Priority: 5, PerUser: 1,
		Campaign: api.Campaign{Name: "Lab Renewal", From: now - 10, Until: now + 7200,
			Discount: api.Discount{Type: "amount", Value: 300}, AllowCoupon: true, AllowMember: true},
		Summary: "3 months + 7 days", Bonus: api.Bonus{Days: 7},
		Scope: api.OfferScope{Plans: []string{"pair"}, Periods: []int{3}, Kinds: []string{"renew"}},
	}
	if err := admin.Do(ctx, "POST", "/v1/admin/promotions", promotion, nil); err != nil {
		return "", err
	}
	coupon := api.CouponTemplate{Trigger: "code", Code: "LABWINTER", Enabled: true, Days: 3, PerUser: 1, Offer: api.Coupon{
		Title: "Lab Coupon", Stackable: true, Discount: api.Discount{Type: "amount", Value: 100},
		Plans: []string{"pair"}, Periods: []int{3}, Kinds: []string{"renew"},
	}}
	if err := admin.Do(ctx, "POST", "/v1/admin/coupon-templates", coupon, nil); err != nil {
		return "", err
	}
	var batch struct{ ID int64 }
	spec := api.GiftBatchWrite{Action: "create", Key: "laboratory", Name: "Lab card", Prefix: "LAB", Until: now + 7200, Count: 1, Offer: api.GiftOffer{Kind: "traffic", Benefit: api.Bonus{Bytes: 2 << 30}}}
	if err := admin.Do(ctx, "POST", "/v1/admin/gift-batches", spec, &batch); err != nil {
		return "", err
	}
	var cards []string
	if err := admin.Do(ctx, "POST", "/v1/admin/gift-batches/export", api.GiftExport{ID: batch.ID, Revision: 1, Confirm: true}, &cards); err != nil {
		return "", err
	}
	return cards[0], nil
}
