package control_test

import (
	"encoding/json"
	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/client"
	"fmt"
	"strings"
	"testing"
	"time"
)

const giftURL = "/v1/admin/gift-batches"
const giftPreviewURL = "/v1/wallet/gifts/preview"
const giftRedeemURL = "/v1/wallet/redeem"

func (x *saleFixture) giftWrite(v api.GiftBatchWrite) int64 {
	x.t.Helper()
	var out struct{ ID int64 }
	must(x.t, x.admin.Do(x.t.Context(), "POST", giftURL, v, &out))
	return out.ID
}
func (x *saleFixture) exportGift(batch, rev int64) []string {
	x.t.Helper()
	var codes []string
	must(x.t, x.admin.Do(x.t.Context(), "POST", giftURL+"/export", api.GiftExport{ID: batch, Revision: rev, Confirm: true}, &codes))
	return codes
}
func (x *saleFixture) giftCards(key string, count int, v api.GiftOffer) (int64, []string) {
	x.t.Helper()
	req := api.GiftBatchWrite{Action: "create", Key: key, Name: "test-" + key, Prefix: "test", Until: time.Now().Unix() + 7200, Count: count, Offer: v}
	batch := x.giftWrite(req)
	expect(x.t, batch > 0 && x.giftWrite(req) == batch, "gift retry")
	out := x.exportGift(batch, 1)
	expect(x.t, len(out) == count && strings.HasPrefix(out[0], "TEST-"), "gift count %d", len(out))
	return batch, out
}
func (x *saleFixture) giftPreview(who client.Client, code string) (api.GiftPreview, api.GiftRedeem) {
	x.t.Helper()
	var p api.GiftPreview
	must(x.t, who.Do(x.t.Context(), "POST", giftPreviewURL, api.Code{Code: code}, &p))
	return p, api.GiftRedeem{Code: code, Expected: p.Version, Expires: p.Expires, Defer: p.Mode == "defer"}
}
func (x *saleFixture) account() api.Account {
	x.t.Helper()
	var a api.Account
	must(x.t, x.user.Do(x.t.Context(), "GET", "/v1/account", nil, &a))
	return a
}
func TestMarketingGiftBatch(t *testing.T) {
	x := sale(t)
	ctx := t.Context()
	b, codes := x.giftCards("gift", 2, api.GiftOffer{Kind: "balance", Amount: 900})
	op, _ := x.staffAccount(t, "tester", "operator")
	expect(t, op.Do(ctx, "POST", giftURL+"/export", api.GiftExport{ID: b, Revision: 1, Confirm: true}, nil) != nil, "cross-author export")
	expect(t, x.admin.Do(ctx, "POST", giftURL+"/export", api.GiftExport{ID: b, Revision: 1}, nil) != nil, "unconfirmed export")
	act := func(action string, rev int64, n int, card int64) {
		x.giftWrite(api.GiftBatchWrite{Key: fmt.Sprint("change", rev), Action: action, ID: b, Revision: rev, Count: n, Card: card})
	}
	act("pause", 1, 0, 0)
	expect(t, x.user.Do(ctx, "POST", giftPreviewURL, api.Code{Code: codes[0]}, nil) != nil, "paused")
	act("resume", 2, 0, 0)
	act("append", 3, 2, 0)
	expect(t, len(x.exportGift(b, 4)) == 4, "append")
	p, r := x.giftPreview(x.user, codes[0])
	expect(t, p.Mode == "balance" && p.Until == 0 && p.Offer.Amount == 900 && p.Suffix == codes[0][len(codes[0])-4:], "invalid preview")
	expect(t, x.user.Do(ctx, "POST", giftRedeemURL, api.Code{Code: r.Code}, nil) != nil, "unconfirmed claim")
	concurrent(t, 6, func() error { return x.user.Do(ctx, "POST", giftRedeemURL, r, nil) })
	expect(t, len(x.exportGift(b, 4)) == 3, "owned card exported")
	var cards []api.GiftCardRecord
	must(t, x.admin.Do(ctx, "POST", giftURL+"/cards", map[string]any{"id": b, "state": "ready"}, &cards))
	expect(t, len(cards) == 3, "wrong count %d", len(cards))
	act("void_card", 4, 0, cards[0].ID)
	var batches []api.GiftBatch
	must(t, x.admin.Do(ctx, "GET", giftURL, nil, &batches))
	expect(t, len(batches) == 1 && batches[0].Total == 4 && batches[0].Redeemed == 1 && batches[0].Revoked == 1, "stats %+v", batches)
	var found int
	must(t, x.db.QueryRow(ctx, "SELECT count(*) FROM gift_batch_cards WHERE owner IS NOT NULL AND sealed IS NULL").Scan(&found))
	expect(t, found == 1, "retained spent card")
	var own []api.GiftCardRecord
	must(t, x.user.Do(ctx, "GET", "/v1/wallet/gifts", nil, &own))
	expect(t, len(own) == 1 && own[0].State == "redeemed", "redemption history")
	data, _ := json.Marshal([]any{batches, cards, own})
	for _, code := range codes {
		expect(t, !strings.Contains(string(data), code), "disclosed gift")
	}
	var balance, carried int64
	must(t, x.db.QueryRow(ctx, "SELECT balance,carried_balance FROM accounts WHERE email=$1", mail).Scan(&balance, &carried))
	expect(t, balance == 900 && carried == 900, "gift should not earn extra commission")
	act("void", 5, 0, 0)
	expect(t, x.user.Do(ctx, "POST", giftPreviewURL, api.Code{Code: codes[1]}, nil) != nil, "voided card")
}
func TestMarketingGiftPlan(t *testing.T) {
	x := sale(t)
	ctx := t.Context()
	_, e := x.db.Exec(ctx, "UPDATE accounts SET expires=0,reset_at=0 WHERE email=$1", mail)
	must(t, e)
	_, traffic := x.giftCards("traffic", 1, api.GiftOffer{Kind: "traffic", Benefit: api.Bonus{Bytes: 40}})
	expect(t, x.user.Do(ctx, "POST", giftPreviewURL, api.Code{Code: traffic[0]}, nil) != nil, "inactive user")
	redeem := func(code, mode string) api.GiftPreview {
		t.Helper()
		p, r := x.giftPreview(x.user, code)
		expect(t, p.Mode == mode, "wrong mode %+v", p)
		must(t, x.user.Do(ctx, "POST", giftRedeemURL, r, nil))
		return p
	}
	_, plan := x.giftCards("plan", 2, api.GiftOffer{Kind: "plan", Plan: "silver", Benefit: api.Bonus{Months: 1}})
	redeem(plan[0], "activate")
	redeem(traffic[0], "traffic")
	a := x.account()
	expect(t, a.Plan == "silver" && a.Quota == 340, "activation or traffic")
	p := redeem(plan[1], "renew")
	expect(t, p.Until > a.Expires && x.account().Expires == p.Until, "same plan renewal")
	_, days := x.giftCards("days", 2, api.GiftOffer{Kind: "duration", Benefit: api.Bonus{Days: 5}})
	b, others := x.giftCards("other", 2, api.GiftOffer{Kind: "plan", Plan: "gold", Benefit: api.Bonus{Days: 9}})
	_, req := x.giftPreview(x.user, others[0])
	req.Defer = false
	expect(t, x.user.Do(ctx, "POST", giftRedeemURL, req, nil) != nil, "missing confirmation")
	redeem(days[0], "duration")
	req.Defer = true
	expect(t, x.user.Do(ctx, "POST", giftRedeemURL, req, nil) != nil, "stale preview")
	later := redeem(others[0], "defer")
	expect(t, x.account().Plan == "silver" && x.user.Do(ctx, "POST", giftPreviewURL, api.Code{Code: others[1]}, nil) != nil, "overwritten reservation")
	x.giftWrite(api.GiftBatchWrite{Action: "void", ID: b, Revision: 1, Key: "void"})
	end := redeem(days[1], "duration").Until
	must(t, x.svc.Maintain(ctx, later.Previous+1))
	expect(t, x.account().Plan == "silver", "missed renewal")
	must(t, x.svc.Maintain(ctx, end+1))
	must(t, x.svc.Maintain(ctx, end+2))
	a = x.account()
	expect(t, a.Plan == "gold" && a.Expires == end+1+9*86400, "schedule failed %+v", a)
	var total int
	must(t, x.db.QueryRow(ctx, "SELECT count(*) FROM orders").Scan(&total))
	expect(t, total == 0, "gift created paid sales")
}
func TestMarketingGiftRace(t *testing.T) {
	x := sale(t)
	ctx := t.Context()
	_, list := x.giftCards("race", 1, api.GiftOffer{Kind: "balance", Amount: 100})
	other := x.device(t)
	x.svc.SignupPlan = "test"
	must(t, other.Do(ctx, "POST", "/v1/auth/register", api.Signup{Email: "racer@example.invalid", Password: pass}, nil))
	_, e := other.Login(ctx, "racer@example.invalid", pass, "racer")
	must(t, e)
	_, a := x.giftPreview(x.user, list[0])
	_, b := x.giftPreview(other, list[0])
	expect(t, x.user.Do(ctx, "POST", giftRedeemURL, b, nil) != nil, "other preview accepted")
	ch := make(chan error, 2)
	go func() { ch <- x.user.Do(ctx, "POST", giftRedeemURL, a, nil) }()
	go func() { ch <- other.Do(ctx, "POST", giftRedeemURL, b, nil) }()
	ok := 0
	for range 2 {
		if <-ch == nil {
			ok++
		}
	}
	expect(t, ok == 1, "winners %d", ok)
}

func TestMarketingGiftRestrictions(t *testing.T) {
	x := sale(t)
	ctx := t.Context()
	_, list := x.giftCards("time", 1, api.GiftOffer{Kind: "plan", Plan: "gold", Benefit: api.Bonus{Days: 20}})
	_, req := x.prepare("silver", 1, "hold")
	o := x.place(req)
	preview := func() error { return x.user.Do(ctx, "POST", giftPreviewURL, api.Code{Code: list[0]}, nil) }
	expect(t, preview() != nil, "pending order bypass")
	must(t, x.user.Do(ctx, "POST", "/v1/orders/"+o.ID+"/cancel", nil, nil))
	must(t, preview())
	var old api.Gift
	must(t, x.admin.Do(ctx, "POST", "/v1/admin/gifts", api.Gift{Amount: 10, Until: time.Now().Unix() + 300}, &old))
	p, r := x.giftPreview(x.user, old.Code)
	expect(t, p.Offer.Amount == 10 && p.Offer.Kind == "balance", "legacy preview")
	must(t, x.user.Do(ctx, "POST", giftRedeemURL, r, nil))
	must(t, x.user.Do(ctx, "POST", giftRedeemURL, api.Code{Code: old.Code}, nil))
	var wallet api.Wallet
	must(t, x.user.Do(ctx, "GET", "/v1/wallet", nil, &wallet))
	expect(t, wallet.Balance == 10, "duplicate legacy")
	var cards []api.GiftCardRecord
	must(t, x.user.Do(ctx, "GET", "/v1/wallet/gifts", nil, &cards))
	expect(t, len(cards) == 1 && cards[0].Offer.Amount == 10, "legacy display")
	bad := api.GiftBatchWrite{Action: "create", Name: "blocked", Prefix: "FC", Key: "blocked", Until: time.Now().Unix() + 300, Count: 1, Offer: api.GiftOffer{Kind: "plan", Plan: "none", Benefit: api.Bonus{Days: 5}}}
	x.adminPost("plans", api.Plan{ID: "none", Name: "none", Quota: 10, Devices: 1})
	expect(t, x.admin.Do(ctx, "POST", giftURL, bad, nil) != nil, "plan without coverage")
}
