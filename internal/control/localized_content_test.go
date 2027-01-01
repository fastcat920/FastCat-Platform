package control_test

import (
	"strings"
	"testing"
	"time"

	"fastcat.local/platform/api"
)

func TestAnnouncementTranslationsShareRelease(t *testing.T) {
	f := newFixture(t, time.Minute)
	c := annWeb(t, f)
	ctx := t.Context()
	a := initialAnn("bilingual")
	a["title_en"] = "  Maintenance  "
	a["body_en"] = "Please reconnect."
	s := saveAnn(t, f, a, "publish")
	var headers, details []annMap
	must(t, c.Do(ctx, "GET", annPublic, nil, &headers))
	expect(t, len(headers) == 1 && headers[0]["title_en"] == "Maintenance" && headers[0]["body_en"] == "" && headers[0]["body"] == "", "headlines only %v", headers)
	must(t, c.Do(ctx, "GET", annAccount+"/bilingual", nil, &details))
	expect(t, len(details) == 1 && details[0]["body_en"] == a["body_en"] && details[0]["title"] == a["title"], "detail %v", details)
	must(t, c.Do(ctx, "POST", annAccount+"/receipt", annMap{"id": s["id"], "round": s["round"], "revision": s["revision"], "read": true}, nil))
	s["title_en"] = "New headline"
	s["body_en"] = " "
	updated := saveAnn(t, f, s, "publish")
	must(t, c.Do(ctx, "GET", annAccount+"/bilingual", nil, &details))
	expect(t, len(details) == 1 && details[0]["read"].(float64) > 0 && details[0]["title_en"] == "New headline" && details[0]["body_en"] == "" && details[0]["body"] == a["body"] && updated["round"] == s["round"], "translations should not reset receipt %v", details)
	updated["body_en"] = strings.Repeat("a", 4801)
	expect(t, f.admin.Do(ctx, "POST", annPath, annMap{"action": "publish", "article": updated}, nil) != nil, "oversized translation accepted")
}

func TestStoreTranslationsSharePlan(t *testing.T) {
	x := sale(t)
	ctx := t.Context()
	p := api.Product{Plan: "silver", NameEN: " Silver ", Description: "套餐说明", DescriptionEN: "Fast plan", Visible: true, Renewable: true, Level: 1, Prices: []api.Price{{Months: 1, Amount: 3000}}}
	x.adminPost("products", p)
	var plans []api.PublicPlan
	must(t, x.user.Do(ctx, "GET", "/v1/public/store", nil, &plans))
	var seen int
	for _, item := range plans {
		if item.Plan == "silver" {
			seen++
			expect(t, item.NameEN == "Silver" && item.Description == "套餐说明" && item.DescriptionEN == "Fast plan", "missing public localization %+v", item)
		}
	}
	expect(t, seen == 1, "duplicate plan")
	q, _ := x.prepare("silver", 1, "translate")
	expect(t, q.PlanNameEN == "Silver" && q.Final == 3000, "quote %+v", q)
	x.purchase("silver", 1, "existing")
	var a api.Account
	must(t, x.user.Do(ctx, "GET", "/v1/account", nil, &a))
	expect(t, a.Plan == "silver" && a.PlanNameEN == "Silver", "missing account translation")
	p.NameEN = strings.Repeat("b", 161)
	expect(t, x.admin.Do(ctx, "POST", "/v1/admin/products", p, nil) != nil, "oversized name accepted")
}
