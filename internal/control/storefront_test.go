package control_test

import (
	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/client"
	"testing"
	"time"
)

func TestStorePersonalPrices(t *testing.T) {
	ctx := t.Context()
	x := sale(t)
	_, err := x.db.Exec(ctx, "UPDATE plans SET bandwidth_mbps=300 WHERE id='silver'")
	must(t, err)
	x.purchase("silver", 1, "existing")
	x.used(150)
	now := time.Now().Unix()
	x.adminPost("benefits", api.Benefits{Email: mail, MemberBP: 1000})
	x.adminPost("coupons", api.Award{Email: mail, Coupon: api.Coupon{ID: "shared", Title: "shared", Stackable: true, From: now - 60, Until: now + 3600, Discount: api.Discount{Type: "amount", Value: 100}}})
	read := func(available bool) {
		var products []api.CatalogItem
		must(t, x.user.Do(ctx, "GET", "/v1/store", nil, &products))
		seen := 0
		for _, p := range products {
			if p.Plan == "silver" {
				expect(t, p.Bandwidth == 300, "member store bandwidth")
			}
			if p.Plan == "bronze" {
				continue
			}
			seen++
			o := p.Offer
			expect(t, o != nil && len(o.Periods) == 2 && o.Periods[0].Months == 1 && o.Lowest.Months == 12, "wrong default %v", o)
			for _, v := range o.Periods {
				expect(t, (v.Coupon == 100) == available, "wrong coupon state %+v", v)
				if available {
					q, _ := x.prepare(p.Plan, v.Months, "compare")
					expect(t, v.Member == q.Member && v.Coupon == q.Coupon && v.Total == q.Final+q.Credit && v.Monthly == q.Monthly, "different checkout and estimate %+v %+v", q, v)
				}
			}
		}
		expect(t, seen == 2, "missing public product")
	}
	read(true)
	read(true)
	guest := client.Client{Base: x.user.Base, HTTP: x.user.HTTP}
	var public []api.PublicPlan
	must(t, guest.Do(ctx, "GET", "/v1/public/store", nil, &public))
	expect(t, len(public) == 3, "missing public offers")
	for _, p := range public {
		if p.Plan == "silver" {
			expect(t, p.Bandwidth == 300, "public store bandwidth")
		}
		for _, a := range p.Offer.Periods {
			expect(t, a.Member == 0 && a.Coupon == 0 && a.Original == a.Total, "private estimate leaked")
		}
	}
	_, req := x.prepare("gold", 1, "hold")
	o := x.place(req)
	read(false)
	must(t, x.user.Do(ctx, "POST", "/v1/orders/"+o.ID+"/cancel", nil, nil))
	read(true)
}

func TestDirectInvitePages(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	c := f.device(t)
	_, err := c.Login(ctx, mail, pass, "invitation")
	must(t, err)
	_, err = f.db.Exec(ctx, `INSERT INTO accounts(id,email,secret,plan_id,expires,registered_at,inviter,closed_at)
 SELECT 'fake-'||i,CASE i WHEN 1 THEN 'ab@example.invalid' ELSE 'li-'||i||'-23@example.invalid' END,'test','test',999,i,a.id,CASE i WHEN 20 THEN 100 ELSE 0 END
 FROM accounts a CROSS JOIN generate_series(0,21)i WHERE a.email=$1`, mail)
	must(t, err)
	page := func(n int) api.InvitePage {
		var p api.InvitePage
		must(t, c.Do(ctx, "POST", "/v1/wallet/invites", api.InviteQuery{Page: n}, &p))
		return p
	}
	a, b := page(1), page(2)
	expect(t, a.More && !b.More && len(a.Items) == 20 && len(b.Items) == 2, "pagination")
	expect(t, a.Items[0].Registered == 21 && a.Items[0].Email == "li***23@example.invalid" && a.Items[1].Closed && a.Items[1].Email == "", "privacy")
	expect(t, b.Items[0].Email == "***@example.invalid" && b.Items[1].Registered == 0, "legacy date")
	expect(t, c.Do(ctx, "POST", "/v1/wallet/invites", map[string]any{"page": 1, "uid": "other"}, nil) != nil, "accepted account override")
}
