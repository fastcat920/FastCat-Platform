package control_test

import (
	"bytes"
	"encoding/json"
	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/client"
	"testing"
	"time"
)

func TestWorkspaceTaskPriority(t *testing.T) {
	f := newFixture(t, time.Minute)
	noticeExec(t, f, `INSERT INTO audit_events(id,actor,role,action,outcome,occurred)
  SELECT 'dashboard-test-'||n, 'manager', 'manager', 'POST /v1/admin/maintenance/apply',
    CASE WHEN n=1 THEN 'failed' ELSE 'ok' END, to_timestamp(n)
  FROM generate_series(1,12) n`)
	var data struct {
		Tasks []struct {
			ID, Result string
			Total      int
		}
	}
	must(t, f.admin.Do(t.Context(), "POST", "/v1/admin/workbench", map[string]int64{"from": 1, "until": 12}, &data))
	expect(t, len(data.Tasks) == 11 && data.Tasks[0].Total == 11 && data.Tasks[0].ID == "dashboard-test-11" && data.Tasks[10].Result == "failed", "chronological task feed changed: %+v", data)
	must(t, f.admin.Do(t.Context(), "POST", "/v1/admin/workbench", map[string]any{"from": 1, "until": 12, "task_preview": true}, &data))
	expect(t, len(data.Tasks) == 5 && data.Tasks[0].Total == 11 && data.Tasks[0].Result == "failed" && data.Tasks[1].ID == "dashboard-test-11", "task preview has wrong order or scope: %+v", data)
}

func TestWorkspaceJobIsolation(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	type menu struct {
		Pages []string `json:"pages"`
	}
	for _, r := range []struct {
		name string
		size int
	}{
		// The web panel groups mail, push and tgbot under one channel page.
		{"manager", 53}, {"operator", 8}, {"finance", 5}, {"support", 7}, {"ops", 15}, {"publisher", 7},
	} {
		staff, _ := f.staffAccount(t, r.name, r.name)
		var m menu
		must(t, staff.Do(ctx, "GET", "/v1/admin/navigation", nil, &m))
		seen := map[string]bool{}
		for _, p := range m.Pages {
			expect(t, !seen[p], "duplicate %s", p)
			seen[p] = true
		}
		for _, key := range []string{"systemJobs", "backups", "deviceStats", "assistance", "legacyNodes"} {
			expect(t, seen[key] == (r.name == "manager"), "%s system access %s", r.name, key)
		}
		expect(t, !seen["site"], "retired site editor visible")
		expect(t, !seen["domains"] && !seen["costs"], "%s has retired cloud pages", r.name)
		for _, k := range []string{"noticeRules", "noticeTemplates", "noticeBroadcast", "noticeHistory"} {
			expect(t, seen[k] == (r.name == "manager"), "%s notice access %s", r.name, k)
		}
		expect(t, seen["serviceStats"] == (r.name == "manager"), "%s service statistics access", r.name)
		expect(t, seen["reception"] == (r.name == "manager"), "%s reception policy access", r.name)
		expect(t, seen["mail"] == (r.name == "manager"), "%s mail settings", r.name)
		expect(t, seen["push"] == (r.name == "manager"), "%s push settings", r.name)
		for _, page := range []string{"tgbot", "cloud", "cloudHosts", "storage", "dns", "gtm", "cf", "certificates", "cloudConfig"} {
			expect(t, seen[page] == (r.name == "manager" || r.name == "ops"), "%s cloud access to %s", r.name, page)
		}
		expect(t, len(seen) == r.size, "%s %v", r.name, m)
		var stats map[string]json.RawMessage
		must(t, staff.Do(ctx, "POST", "/v1/admin/workbench", map[string]int64{"from": 1, "until": 50000}, &stats))
		expect(t, seen["orders"] == (stats["finance"] != nil) && seen["coupons"] == (stats["operator"] != nil) && seen["desk"] == (stats["support"] != nil), "%s leaked result", r.name)
		for _, pair := range [][2]string{{"legacyNodes", "legacy-nodes"}, {"mail", "mail"}, {"alerts", "alerts"}, {"seats", "seats"}, {"reception", "support/policy"}, {"serviceStats", "support/stats/7"}, {"referrals", "referral-policy"}, {"replies", "support/replies"}} {
			err := staff.Do(ctx, "GET", "/v1/admin/"+pair[1], nil, nil)
			expect(t, (err == nil) == seen[pair[0]], "%s %s %+v", r.name, pair[0], err)
		}
	}
}
func TestWorkspaceGiftLedgerAndReferral(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t, time.Minute)
	ops, _ := f.staffAccount(t, "operator", "operator")
	cash, _ := f.staffAccount(t, "finance", "finance")
	post := func(c client.Client, path string, v, out any) error {
		return c.Do(ctx, "POST", "/v1/admin/"+path, v, out)
	}
	var card api.Gift
	must(t, post(ops, "gifts", api.Gift{Amount: 1200, Until: time.Now().Unix() + 3600}, &card))
	user := f.device(t)
	_, err := user.Login(ctx, mail, pass, "test")
	must(t, err)
	for range 2 {
		must(t, user.Do(ctx, "POST", "/v1/wallet/redeem", api.Code{Code: card.Code}, nil))
	}
	var data json.RawMessage
	for _, v := range []string{"referrals", "commissions", "coupons", "gifts"} {
		must(t, post(ops, "marketing", map[string]string{"view": v}, &data))
		if v == "gifts" {
			expect(t, bytes.Contains(data, []byte(card.Code[len(card.Code)-4:])) && bytes.Contains(data, []byte("redeemed")) && !bytes.Contains(data, []byte(card.Code)) && !bytes.Contains(data, []byte(api.Hash([]byte(card.Code)))), "gift disclosure")
		}
	}
	expect(t, post(ops, "ledger", map[string]any{}, nil) != nil, "marketing saw wallet")
	must(t, post(cash, "ledger", map[string]string{"search": mail}, &data))
	expect(t, bytes.Contains(data, []byte("1200")) && !bytes.Contains(data, []byte(api.Hash([]byte(card.Code)))), "ledger mismatch")
	policy := map[string]any{"revision": 1, "bp": 2500, "all_orders": true}
	must(t, post(ops, "referral-policy", policy, nil))
	expect(t, post(ops, "referral-policy", policy, nil) != nil, "stale policy")
	var before api.Wallet
	must(t, user.Do(ctx, "GET", "/v1/wallet", nil, &before))
	expect(t, before.Balance == 1200 && before.ReferralBP == 0, "prior account changed %v", before)
	must(t, post(ops, "benefits", api.Benefits{Email: mail, UseDefault: true}, nil))
	var after api.Wallet
	must(t, user.Do(ctx, "GET", "/v1/wallet", nil, &after))
	expect(t, after.ReferralBP == 2500 && after.Balance == 1200, "opt in")
}

func TestSiteSettingsPublicationAndPrice(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t, time.Minute)
	publisher, _ := f.staffAccount(t, "pub", "publisher")
	member := f.device(t)
	expect(t, f.admin.Do(ctx, "POST", "/v1/admin/site", map[string]any{"page": "intro", "locale": "zh", "title": "test", "body": "body", "published": true}, nil) != nil, "site publishing still enabled")
	expect(t, publisher.Do(ctx, "GET", "/v1/admin/settings", nil, nil) != nil, "publisher accessed settings")
	must(t, f.admin.Do(ctx, "GET", "/v1/admin/settings", nil, nil))
	in := map[string]any{"revision": 1, "urls": map[string]string{"admin": "https://login:secret@example.invalid"}}
	expect(t, f.admin.Do(ctx, "POST", "/v1/admin/settings", in, nil) != nil, "credential persisted")
	in["urls"] = map[string]string{"admin": "https://admin.example.invalid"}
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/settings", in, nil))
	for i, scope := range []string{"web", "app"} {
		a := api.Article{ID: scope, Title: scope, Body: "published", Audience: scope, Published: true, Kind: "guide"}
		must(t, publisher.Do(ctx, "POST", "/v1/admin/content", a, nil))
		var list []api.Article
		must(t, publisher.Do(ctx, "GET", "/v1/admin/content/guide", nil, &list))
		expect(t, len(list) == i+1, "missing guide")
		must(t, publisher.Do(ctx, "GET", "/v1/admin/content/notice", nil, &list))
		expect(t, len(list) == 0, "guide visible in notices")
		must(t, member.Do(ctx, "GET", "/v1/public/articles/"+scope, nil, &list))
		expect(t, len(list) == 1 && list[0].Audience == scope && list[0].Editor == "", "scope or editor leaked %d", i)
	}
	now := time.Now().Unix()
	price := api.Price{Months: 1, Amount: 10000, Campaign: &api.Campaign{Name: "promo", From: now, Until: now + 1000, Discount: api.Discount{Type: "amount", Value: 2000}, AllowMember: true, AllowCoupon: true}}
	var quotes []api.Quote
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/campaigns/price", map[string]any{"price": price, "member": 1000, "coupon": 500, "stack": true}, &quotes))
	expect(t, len(quotes) == 4 && quotes[0].Final == 8000 && quotes[1].Final == 7200 && quotes[2].Final == 7500 && quotes[3].Final == 6700, "pricing mismatch %v", quotes)
}
