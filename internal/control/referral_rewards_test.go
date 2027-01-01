package control_test

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/client"
	"regexp"
	"strings"
	"testing"
	"time"
)

const sponsorMail = "sponsor@example.invalid"

func (x *saleFixture) sponsor(opts api.ReferralOptions) client.Client {
	t := x.t
	t.Helper()
	x.adminPost("accounts", api.NewAccount{Email: sponsorMail, Password: pass, Plan: "test", Expires: time.Now().Unix() + 40*86400})
	x.adminPost("benefits", api.Benefits{Email: sponsorMail, UseDefault: true})
	x.adminPost("referral-policy", api.ReferralPolicy{Revision: 1, BP: 1000, All: true, Options: &opts})
	_, e := x.db.Exec(t.Context(), "UPDATE accounts SET inviter=(SELECT id FROM accounts WHERE email=$1),registered_at=$3 WHERE email=$2", sponsorMail, mail, time.Now().Unix())
	must(t, e)
	c := x.device(t)
	_, e = c.Login(t.Context(), sponsorMail, pass, "sponsor")
	must(t, e)
	return c
}
func referralWallet(t *testing.T, c client.Client) api.Wallet {
	t.Helper()
	var w api.Wallet
	must(t, c.Do(t.Context(), "GET", "/v1/wallet", nil, &w))
	return w
}
func (x *saleFixture) refundReward(o api.Order, n int64, k string) {
	t := x.t
	t.Helper()
	r := api.Refund{Reference: k, Payment: "pay-" + o.Number, Order: o.ID, Currency: "CNY", Amount: n, Timestamp: time.Now().Unix()}
	b, e := json.Marshal(r)
	must(t, e)
	h := hmac.New(sha256.New, x.key)
	h.Write([]byte("FastCat refund v1\n"))
	h.Write(b)
	c := client.Client{Base: x.admin.Base, HTTP: x.admin.HTTP}
	req, e := c.Request(t.Context(), "POST", "/v1/payments/refund", r)
	must(t, e)
	req.Header.Set("X-FCP-Payment", hex.EncodeToString(h.Sum(nil)))
	res, e := c.HTTP.Do(req)
	must(t, e)
	res.Body.Close()
	expect(t, res.StatusCode == 200, "refund failed %d", res.StatusCode)
}
func TestMarketingRewardDelay(t *testing.T) {
	x := sale(t)
	ctx := t.Context()
	sponsor := x.sponsor(api.ReferralOptions{Kinds: []string{"first"}, DelayDays: 3, Minimum: 500, Months: 1, Inviter: api.Bonus{Days: 5}, Invitee: api.Bonus{Bytes: 10}})
	first := x.purchase("silver", 1, "first")
	w := referralWallet(t, sponsor)
	expect(t, w.Commission == 0 && w.Pending == 300 && w.Valid == 1 && w.Policy.DelayDays == 3, "wrong pending %+v", w)
	x.refundReward(first, 301, "r-1")
	x.refundReward(first, 301, "r-1")
	x.refundReward(first, 299, "r-2")
	rows := []api.RewardRecord{}
	must(t, sponsor.Do(ctx, "GET", "/v1/wallet/rewards", nil, &rows))
	expect(t, len(rows) == 1 && rows[0].Order == "" && rows[0].Email == "" && rows[0].Invited != mail && strings.Contains(rows[0].Invited, "***") && rows[0].Net == 240 && rows[0].State == "pending", "mask and adjustment %+v", rows)
	due := rows[0].Due
	x.purchase("silver", 1, "second")
	must(t, x.svc.Maintain(ctx, due-1))
	expect(t, referralWallet(t, sponsor).Pending == 240, "early payout")
	concurrent(t, 3, func() error { return x.svc.Maintain(ctx, due) })
	w = referralWallet(t, sponsor)
	expect(t, w.Pending == 0 && w.Commission == 240, "delayed reward duplicated %+v", w)
	var grants int
	must(t, x.db.QueryRow(ctx, "SELECT count(*) FROM benefit_grants WHERE source IN ('referral','invitee') AND applied IS NOT NULL").Scan(&grants))
	expect(t, grants == 2, "applied perks %d", grants)
	must(t, x.admin.Do(ctx, "POST", "/v1/admin/referral-rewards", map[string]string{"state": "adjusted", "search": first.Number}, &rows))
	expect(t, len(rows) == 1 && rows[0].Net == 240 && rows[0].Original == 300 && rows[0].Email == sponsorMail && rows[0].Invited == mail, "admin view %+v", rows)
	must(t, x.user.Do(ctx, "GET", "/v1/wallet/rewards", nil, &rows))
	expect(t, len(rows) == 0, "foreign payout")
}
func TestMarketingRewardCancelledBeforeDue(t *testing.T) {
	x := sale(t)
	ctx := t.Context()
	c := x.sponsor(api.ReferralOptions{DelayDays: 2, Invitee: api.Bonus{Days: 3}})
	o := x.purchase("silver", 1, "paid")
	x.refundReward(o, 3000, "full")
	must(t, x.svc.Maintain(ctx, o.Paid+2*86400))
	w := referralWallet(t, c)
	expect(t, w.Pending == 0 && w.Commission == 0 && w.Valid == 0, "cancel %+v", w)
	var n int
	must(t, x.db.QueryRow(ctx, "SELECT count(*) FROM benefit_grants WHERE reference=$1", o.ID).Scan(&n))
	expect(t, n == 0, "cancelled benefit issued")
}
func TestMarketingRewardRefundAndDebt(t *testing.T) {
	x := sale(t)
	ctx := t.Context()
	c := x.sponsor(api.ReferralOptions{MinWithdrawal: 200})
	o := x.purchase("silver", 1, "earn")
	mv := api.Movement{Key: "tr", Amount: 250}
	must(t, c.Do(ctx, "POST", "/v1/wallet/transfer", mv, nil))
	x.refundReward(o, 2000, "refund")
	x.refundReward(o, 2000, "refund")
	w := referralWallet(t, c)
	expect(t, w.Balance == 250 && w.Commission == 0 && w.Debt == 150, "first refund %+v", w)
	var carried int64
	must(t, x.db.QueryRow(ctx, "SELECT carried_balance FROM accounts WHERE email=$1", sponsorMail).Scan(&carried))
	expect(t, carried == 250, "commission became new funding")
	x.purchase("silver", 1, "recover")
	w = referralWallet(t, c)
	expect(t, w.Commission == 150 && w.Debt == 0, "offset %+v", w)
	expect(t, c.Do(ctx, "POST", "/v1/wallet/withdraw", api.Movement{Key: "low", Amount: 120, Destination: "test", Method: "manual"}, nil) != nil, "below threshold")
	x.refundReward(o, 1000, "rest")
	expect(t, referralWallet(t, c).Commission == 50, "cumulative refund")
	must(t, x.svc.Migrate(ctx))
	must(t, x.svc.Migrate(ctx))
	w = referralWallet(t, c)
	expect(t, w.Commission == 50 && w.Balance == 250 && w.Policy.MinWithdrawal == 200, "migration %+v", w)
	var delta, debt int64
	must(t, x.db.QueryRow(ctx, "SELECT sum(delta),sum(debt_change) FROM referral_corrections").Scan(&delta, &debt))
	expect(t, delta == -300 && debt == 0, "audit mismatch")
}
func TestMarketingRewardLimits(t *testing.T) {
	x := sale(t)
	ctx := t.Context()
	c := x.sponsor(api.ReferralOptions{MaxOrders: 2, MonthlyCap: 450, NoTransfer: true, NoWithdrawal: true})
	x.purchase("silver", 1, "a")
	x.purchase("silver", 1, "b")
	x.purchase("silver", 1, "c")
	w := referralWallet(t, c)
	expect(t, w.Commission == 450, "cap %+v", w)
	expect(t, c.Do(ctx, "POST", "/v1/wallet/transfer", api.Movement{Key: "mv", Amount: 50}, nil) != nil, "transfer policy")
	expect(t, c.Do(ctx, "POST", "/v1/wallet/withdraw", api.Movement{Key: "with", Amount: 50, Destination: "test", Method: "manual"}, nil) != nil, "withdraw policy")
	x.adminPost("referral-policy", map[string]any{"revision": 2, "bp": 1000, "all_orders": true})
	expect(t, referralWallet(t, c).Policy.NoTransfer, "legacy edit dropped options")
	expect(t, x.admin.Do(ctx, "POST", "/v1/admin/referral-policy", api.ReferralPolicy{Revision: 3, BP: 100, Options: &api.ReferralOptions{Kinds: []string{"reset"}}}, nil) != nil, "invalid eligible kind")
}
func TestInviteFormatUpgrade(t *testing.T) {
	x := sale(t)
	ctx := t.Context()
	x.sponsor(api.ReferralOptions{})
	_, err := x.db.Exec(ctx, `DELETE FROM invite_format_migrations;
 UPDATE accounts SET invite_code='legacy-'||member_no;
 CREATE TABLE invite_before AS SELECT id,invite_code,inviter,commission,promoter_revision FROM accounts`)
	must(t, err)
	must(t, x.svc.Migrate(ctx))
	must(t, x.svc.Migrate(ctx))
	var good bool
	must(t, x.db.QueryRow(ctx, `SELECT count(*)>=2 AND count(DISTINCT a.invite_code)=count(*) AND bool_and(
 a.invite_code ~ '^[A-Za-z0-9]{8}$' AND a.invite_code<>b.invite_code AND
 a.promoter_revision=b.promoter_revision+1 AND a.inviter IS NOT DISTINCT FROM b.inviter AND a.commission=b.commission)
 FROM accounts a JOIN invite_before b USING(id)`).Scan(&good))
	expect(t, good, "invite upgrade must rotate exactly once and preserve sponsor and commission")
}
func TestMarketingPromoterRegistration(t *testing.T) {
	x := sale(t)
	ctx := t.Context()
	x.svc.SignupPlan = "test"
	a := x.saveTemplate(template("referral"))
	x.saveTemplate(template("referral"))
	c := x.sponsor(api.ReferralOptions{CouponID: a.ID})
	w := referralWallet(t, c)
	expect(t, w.Code != "" && w.Policy.CouponID == 0, "code privacy %+v", w)
	register := func(k string) error {
		return x.device(t).Do(ctx, "POST", "/v1/auth/register", api.Signup{Email: "signup@example.invalid", Password: pass, Invite: k}, nil)
	}
	promoters := func() api.Promoter {
		var rows []api.Promoter
		must(t, x.admin.Do(ctx, "POST", "/v1/admin/promoters", map[string]string{"search": sponsorMail}, &rows))
		expect(t, len(rows) == 1, "promoters %+v", rows)
		return rows[0]
	}
	p := promoters()
	op := api.PromoterEdit{ID: p.ID, Revision: p.Revision, Action: "disable"}
	x.adminPost("promoters/update", op)
	expect(t, x.admin.Do(ctx, "POST", "/v1/admin/promoters/update", op, nil) != nil, "stale edit")
	x.purchase("silver", 1, "disabled")
	w2 := referralWallet(t, c)
	expect(t, w2.Disabled && w2.Code == "" && w2.Commission == 0 && register(w.Code) != nil, "disabled signup or commission")
	for _, action := range []string{"rotate", "enable", "rate"} {
		op.Action = action
		op.Revision = promoters().Revision
		op.Custom = true
		op.BP = 2000
		op.All = true
		x.adminPost("promoters/update", op)
	}
	code := referralWallet(t, c).Code
	expect(t, regexp.MustCompile("^[a-zA-Z0-9]{8}$").MatchString(code) && code != w.Code && register(w.Code) != nil, "stale code")
	must(t, register(code))
	var valid bool
	must(t, x.db.QueryRow(ctx, "SELECT invite_code ~ '^[A-Za-z0-9]{8}$' FROM accounts WHERE email='signup@example.invalid'").Scan(&valid))
	expect(t, valid, "signup code format")
	var count int
	must(t, x.db.QueryRow(ctx, "SELECT count(*) FROM coupons c JOIN accounts a ON a.id=c.account_id WHERE a.email='signup@example.invalid' AND c.template_id=$1", a.ID).Scan(&count))
	expect(t, count == 1, "signup template")
	x.purchase("silver", 1, "custom")
	p = promoters()
	expect(t, p.Invited == 2 && p.Valid == 1 && p.Custom && p.Earned == 600, "invitation stats %+v", p)
}
func TestMarketingRewardWithdrawalReturn(t *testing.T) {
	x := sale(t)
	ctx := t.Context()
	c := x.sponsor(api.ReferralOptions{})
	o := x.purchase("silver", 1, "commission")
	must(t, c.Do(ctx, "POST", "/v1/wallet/withdraw", api.Movement{Key: "cash", Amount: 250, Destination: "test", Method: "manual"}, nil))
	var oid string
	must(t, x.db.QueryRow(ctx, "SELECT id FROM withdrawals").Scan(&oid))
	x.refundReward(o, 2700, "adjust")
	expect(t, x.admin.Do(ctx, "POST", "/v1/admin/withdrawals/"+oid, api.Decision{Amount: 250, Approve: true}, nil) != nil, "paid despite debt")
	x.adminPost("withdrawals/"+oid, api.Decision{Amount: 250, Reason: "refund"})
	w := referralWallet(t, c)
	expect(t, w.Debt == 0 && w.Commission == 30, "debt after return %+v", w)
	var overview api.ReferralOverview
	must(t, x.admin.Do(ctx, "GET", "/v1/admin/referral-overview", nil, &overview))
	expect(t, overview.Linked == 1 && overview.Earned == 30 && overview.Valid == 1, "overview %+v", overview)
	var invites []api.InvitationLink
	must(t, x.admin.Do(ctx, "POST", "/v1/admin/invitation-links", map[string]any{"conditions": []map[string]string{{"field": "email", "op": "=", "value": sponsorMail}, {"field": "valid", "op": "=", "value": "true"}}}, &invites))
	expect(t, len(invites) == 1 && invites[0].Earned == 30 && invites[0].Invited == mail, "links %+v", invites)
}

func TestMarketingRewardHistory(t *testing.T) {
	x := sale(t)
	ctx := t.Context()
	c := x.sponsor(api.ReferralOptions{})
	o := x.purchase("silver", 1, "old")
	// Recreate an old settled referral. A pre-migration refund stays in review.
	_, e := x.db.Exec(ctx, "DELETE FROM referral_rewards WHERE order_id=$1", o.ID)
	must(t, e)
	x.refundReward(o, 300, "historic")
	for range 2 {
		must(t, x.svc.Migrate(ctx))
	}
	var rows []api.RewardRecord
	must(t, c.Do(ctx, "GET", "/v1/wallet/rewards", nil, &rows))
	expect(t, len(rows) == 1 && rows[0].Net == 300 && rows[0].Base == 3000 && referralWallet(t, c).Commission == 300, "history changed %+v", rows)
	x.refundReward(o, 600, "after")
	expect(t, referralWallet(t, c).Commission == 240, "old refund applied twice")
}
func TestMarketingRewardPerBuyerLimit(t *testing.T) {
	x := sale(t)
	ctx := t.Context()
	c := x.sponsor(api.ReferralOptions{MaxOrders: 1})
	x.purchase("silver", 1, "valid")
	x.purchase("silver", 1, "exceeds")
	expect(t, referralWallet(t, c).Commission == 300, "per-buyer limit ignored")
	var rec []api.RewardRecord
	must(t, x.admin.Do(ctx, "POST", "/v1/admin/referral-rewards", map[string]any{"conditions": []map[string]string{{"field": "net", "value": "3.01", "op": ">="}}}, &rec))
	expect(t, len(rec) == 0, "amount filter")
}
