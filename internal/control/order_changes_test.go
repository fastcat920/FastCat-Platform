package control_test

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/client"
)

type saleFixture struct {
	*fixture
	t    *testing.T
	user client.Client
	key  []byte
}

func sale(t *testing.T) *saleFixture {
	t.Helper()
	f := newFixture(t, time.Minute)
	f.svc.PaymentKey = secureRandom(32)
	x := &saleFixture{fixture: f, t: t, user: f.device(t), key: f.svc.PaymentKey}
	_, err := x.user.Login(t.Context(), mail, pass, "order-test")
	must(t, err)
	for _, v := range []struct {
		id     string
		level  int
		amount int64
	}{{"silver", 1, 3000}, {"gold", 2, 5000}, {"bronze", 0, 1000}} {
		x.adminPost("plans", api.Plan{ID: v.id, Name: v.id, Devices: 2, Quota: 300})
		f.backupLine(t, v.id)
		x.adminPost("products", api.Product{Plan: v.id, Visible: true, Renewable: true, Advance: true, Level: v.level, Prices: []api.Price{{Months: 1, Amount: v.amount}, {Months: 12, Amount: v.amount * 8}, {Months: 0, Amount: 50}}})
	}
	return x
}
func (x *saleFixture) adminPost(path string, body any) {
	x.t.Helper()
	must(x.t, x.admin.Do(x.t.Context(), "POST", "/v1/admin/"+path, body, nil))
}
func (x *saleFixture) prepare(plan string, n int, key string) (api.Quote, api.Checkout) {
	x.t.Helper()
	cart := api.Cart{Plan: plan, Action: "purchase", Months: n}
	var q api.Quote
	must(x.t, x.user.Do(x.t.Context(), "POST", "/v1/store/quote", cart, &q))
	return q, api.Checkout{Cart: cart, Expected: q.Version, Expires: q.ValidUntil, Key: key}
}
func (x *saleFixture) place(req api.Checkout) api.Order {
	x.t.Helper()
	var o api.Order
	must(x.t, x.user.Do(x.t.Context(), "POST", "/v1/orders", req, &o))
	return o
}
func (x *saleFixture) pay(o api.Order) api.Order {
	x.t.Helper()
	if o.State == "pending" {
		p := api.Payment{Reference: "pay-" + o.Number, Order: o.ID, Amount: o.Quote.Payable, Currency: "CNY", Timestamp: time.Now().Unix()}
		expect(x.t, x.payment(x.t, p, x.key) == 200, "settlement failed")
	}
	var result api.Order
	must(x.t, x.user.Do(x.t.Context(), "GET", "/v1/orders/"+o.ID, nil, &result))
	expect(x.t, result.State == "paid", "expected paid")
	return result
}
func (x *saleFixture) purchase(plan string, n int, key string) api.Order {
	x.t.Helper()
	_, req := x.prepare(plan, n, key)
	return x.pay(x.place(req))
}
func (x *saleFixture) used(n int64) {
	x.t.Helper()
	_, e := x.db.Exec(x.t.Context(), "UPDATE accounts SET used=$1 WHERE email=$2", n, mail)
	must(x.t, e)
}
func TestChangeHoldAndSwitch(t *testing.T) {
	x := sale(t)
	ctx := t.Context()
	first := x.purchase("silver", 1, "first")
	expect(t, first.Quote.Kind == "first" && first.ServiceUntil > first.Paid, "first paid")
	x.used(150)
	q, req := x.prepare("gold", 1, "exchange")
	expect(t, q.Kind == "change" && q.Credit == 1500 && q.Final == 3500 && q.Payable == 3500 && q.Change.Sources[0] == first.Number, "exchange quote %+v", q)
	x.used(180)
	expect(t, errors.Is(x.user.Do(ctx, "POST", "/v1/orders", req, nil), api.Error{Code: "reconfirm"}), "stale quote")
	x.used(150)
	hold := x.place(req)
	check := func(reserved, consumed int) {
		var r, c int
		must(t, x.db.QueryRow(ctx, "SELECT count(reserved_by),count(consumed_by) FROM order_periods WHERE order_id=$1", first.ID).Scan(&r, &c))
		expect(t, r == reserved && c == consumed, "reservation %d/%d", r, c)
	}
	check(1, 0)
	must(t, x.user.Do(ctx, "POST", "/v1/orders/"+hold.ID+"/cancel", nil, nil))
	check(0, 0)
	req.Key = "expire"
	pending := x.place(req)
	must(t, x.svc.Maintain(ctx, pending.Expires+1))
	check(0, 0)
	req.Key = "complete"
	switched := x.pay(x.place(req))
	check(0, 1)
	expect(t, switched.Quote.Credit == 1500 && switched.ServiceUntil > switched.Paid, "new term")
	var a api.Account
	must(t, x.user.Do(ctx, "GET", "/v1/account", nil, &a))
	expect(t, a.Used == 0 && a.Expires == switched.ServiceUntil && a.Plan == "gold", "account %+v", a)
	var page struct{ Items []api.Order }
	must(t, x.admin.Do(ctx, "POST", "/v1/admin/orders/search", map[string]string{"action": "change", "search": switched.Number}, &page))
	expect(t, len(page.Items) == 1 && page.Items[0].ID == switched.ID, "order class filter")
	x.used(60)
	back, _ := x.prepare("silver", 1, "back")
	expect(t, back.Credit == 3000 && back.Returned == 1000 && len(back.Change.Sources) == 1 && back.Change.Sources[0] == switched.Number, "previous credit twice or lost %+v", back)
}
func TestPlanSwitchPolicy(t *testing.T) {
	x := sale(t)
	ctx := t.Context()
	x.purchase("silver", 12, "annual")
	x.used(300)
	q, _ := x.prepare("gold", 1, "preview")
	expect(t, q.Change.Current == 0 && q.Change.Future == 22000 && q.Change.FutureMonths == 11, "annual savings %+v", q.Change)
	expect(t, x.user.Do(ctx, "POST", "/v1/store/quote", api.Cart{Plan: "silver", Action: "reset"}, nil) != nil, "reset accepted")
	q, _ = x.prepare("gold", 1, "afterreset")
	expect(t, q.Change.Current == 0 && q.Change.Future == 22000, "reset inflated savings")
	var p api.OrderPolicy
	must(t, x.admin.Do(ctx, "GET", "/v1/admin/order-policy", nil, &p))
	p.Downgrade = false
	p.Surplus = "cap"
	x.adminPost("order-policy", p)
	expect(t, x.admin.Do(ctx, "POST", "/v1/admin/order-policy", p, nil) != nil, "overwrote new settings")
	expect(t, errors.Is(x.user.Do(ctx, "POST", "/v1/store/quote", api.Cart{Plan: "bronze", Months: 1, Action: "purchase"}, nil), api.Error{Code: "downgrade_disabled"}), "downgrade")
	q, _ = x.prepare("gold", 1, "cap")
	expect(t, q.Returned == 0 && q.Change.Forfeited == 17000, "cap not applied")
	p.Revision++
	p.AllowChange = false
	x.adminPost("order-policy", p)
	expect(t, errors.Is(x.user.Do(ctx, "POST", "/v1/store/quote", api.Cart{Plan: "gold", Months: 1, Action: "purchase"}, nil), api.Error{Code: "change_disabled"}), "switch not blocked")
}

func TestChangeReturnsOnceAndDoesNotDoubleCommission(t *testing.T) {
	x := sale(t)
	ctx := t.Context()
	x.adminPost("accounts", api.NewAccount{Email: "referrer@example.invalid", Password: pass, Plan: "test", Expires: time.Now().Unix() + 10000})
	_, err := x.db.Exec(ctx, "UPDATE accounts SET referral_bp=1000,all_orders=true WHERE email<>$1", mail)
	must(t, err)
	_, err = x.db.Exec(ctx, "UPDATE accounts SET inviter=(SELECT id FROM accounts WHERE email<>$1) WHERE email=$1", mail)
	must(t, err)
	x.purchase("gold", 1, "initial")
	x.used(60)
	q, req := x.prepare("bronze", 1, "down")
	expect(t, q.Change.Current == 4000 && q.Credit == 1000 && q.Returned == 3000 && q.Payable == 0, "surplus %+v", q)
	concurrent(t, 8, func() error { return x.user.Do(ctx, "POST", "/v1/orders", req, nil) })
	expect(t, x.place(req).State == "paid", "zero settlement")
	check := func(balance, comm int64) {
		t.Helper()
		var wallet, carried, earned int64
		must(t, x.db.QueryRow(ctx, "SELECT balance,carried_balance,(SELECT commission FROM accounts WHERE email<>$1) FROM accounts WHERE email=$1", mail).Scan(&wallet, &carried, &earned))
		expect(t, wallet == balance && carried == balance && earned == comm, "wallet %d carried %d commission %d", wallet, carried, earned)
	}
	check(3000, 500)
	x.used(150)
	v, next := x.prepare("gold", 1, "again")
	expect(t, v.Credit == 500 && v.Reused == 3000 && v.Payable == 1500, "second switch %+v", v)
	held := x.place(next)
	check(0, 500)
	must(t, x.user.Do(ctx, "POST", "/v1/orders/"+held.ID+"/cancel", nil, nil))
	check(3000, 500)
	next.Key = "switchpay"
	x.pay(x.place(next))
	check(0, 650)
	var n int
	must(t, x.db.QueryRow(ctx, "SELECT count(*) FROM money_ledger WHERE event='change_return'").Scan(&n))
	expect(t, n == 1, "duplicate wallet return")
}
func TestChangeRefund(t *testing.T) {
	x := sale(t)
	ctx := t.Context()
	source := x.purchase("silver", 1, "first")
	x.used(150)
	_, req := x.prepare("gold", 1, "before")
	held := x.place(req)
	refund := func(ref string) {
		r := api.Refund{Reference: ref, Payment: "pay-" + source.Number, Order: source.ID, Currency: "CNY", Amount: 600, Timestamp: time.Now().Unix()}
		body, err := json.Marshal(r)
		must(t, err)
		mac := hmac.New(sha256.New, x.key)
		mac.Write([]byte("FastCat refund v1\n"))
		mac.Write(body)
		c := client.Client{Base: x.admin.Base, HTTP: x.admin.HTTP}
		req, err := c.Request(ctx, "POST", "/v1/payments/refund", r)
		must(t, err)
		req.Header.Set("X-FCP-Payment", hex.EncodeToString(mac.Sum(nil)))
		res, err := c.HTTP.Do(req)
		must(t, err)
		defer res.Body.Close()
		expect(t, res.StatusCode == 200, "refund: %d", res.StatusCode)
	}
	refund("before")
	refund("before")
	expect(t, x.place(req).State == "cancelled", "stale credit still payable %s", held.ID)
	changed := x.purchase("gold", 1, "after")
	expect(t, changed.Quote.Credit == 1200, "refund not removed")
	refund("after")
	var queue []api.RefundReview
	must(t, x.admin.Do(ctx, "GET", "/v1/admin/refunds", nil, &queue))
	expect(t, len(queue) == 2 && queue[0].AppliedTo == changed.Number && queue[0].State == "review", "receipt review %+v", queue)
}

func TestLegacyOrderUpgrade(t *testing.T) {
	x := sale(t)
	ctx := t.Context()
	original := x.purchase("silver", 12, "legacy")
	x.used(150)
	var expected api.Account
	must(t, x.user.Do(ctx, "GET", "/v1/account", nil, &expected))
	_, e := x.db.Exec(ctx, "DELETE FROM order_periods WHERE order_id=$1", original.ID)
	must(t, e)
	_, e = x.db.Exec(ctx, "UPDATE orders SET order_no=NULL,service_until=0,quote=quote-'kind'-'plan_name' WHERE id=$1", original.ID)
	must(t, e)
	for range 2 {
		must(t, x.svc.Migrate(ctx))
	}
	var reloaded api.Order
	must(t, x.user.Do(ctx, "GET", "/v1/orders/"+original.ID, nil, &reloaded))
	expect(t, reloaded.ID == original.ID && reloaded.Number == original.ID && reloaded.Quote.Kind == "first" && reloaded.ServiceUntil == original.ServiceUntil && reloaded.Quote.Final == original.Quote.Final, "history changed %+v", reloaded)
	var current api.Account
	must(t, x.user.Do(ctx, "GET", "/v1/account", nil, &current))
	expect(t, current.Expires == expected.Expires && current.Used == expected.Used && current.Plan == expected.Plan, "account changed")
	q, _ := x.prepare("gold", 1, "switch")
	expect(t, q.Change.Current == 1000 && q.Change.Future == 22000 && q.Change.Sources[0] == original.ID, "missing old basis %+v", q.Change)
	var n int
	must(t, x.db.QueryRow(ctx, "SELECT count(*) FROM order_periods WHERE order_id=$1", original.ID).Scan(&n))
	expect(t, n == 12, "duplicate legacy periods")
}

func TestLegacyUncertainNotForfeited(t *testing.T) {
	x := sale(t)
	ctx := t.Context()
	original := x.purchase("silver", 1, "legacy")
	_, e := x.db.Exec(ctx, "DELETE FROM order_periods WHERE order_id=$1", original.ID)
	must(t, e)
	_, e = x.db.Exec(ctx, "UPDATE orders SET order_no=NULL,service_until=0,quote=quote-'kind' WHERE id=$1", original.ID)
	must(t, e)
	_, e = x.db.Exec(ctx, "UPDATE accounts SET expires=expires+123 WHERE email=$1", mail)
	must(t, e)
	must(t, x.svc.Migrate(ctx))
	q, req := x.prepare("gold", 1, "blocked")
	expect(t, q.Change.Method == "unverified" && q.Credit == 0, "trusted broken history")
	expect(t, errors.Is(x.user.Do(ctx, "POST", "/v1/orders", req, nil), api.Error{Code: "credit_unverified"}), "silently lost value")
	renew, renewal := x.prepare("silver", 1, "ok")
	expect(t, renew.Kind == "renew", "blocked renewal")
	renewal.AcceptNoCredit = true
	expect(t, errors.Is(x.user.Do(ctx, "POST", "/v1/orders", renewal, nil), api.Error{Code: "reconfirm"}), "accepted stale consent")
	req.AcceptNoCredit = true
	o := x.place(req)
	expect(t, x.place(req).ID == o.ID, "duplicate change")
	paid := x.pay(o)
	expect(t, paid.State == "paid" && paid.Quote.Credit == 0 && paid.Quote.Returned == 0 && paid.Quote.Payable == q.Payable, "unexpected waiver settlement")
}

func TestCreditAdvanceAndQuoteTime(t *testing.T) {
	x := sale(t)
	ctx := t.Context()
	x.purchase("silver", 12, "annual")
	x.used(298)
	var a api.Account
	must(t, x.user.Do(ctx, "GET", "/v1/account", nil, &a))
	must(t, x.user.Do(ctx, "POST", "/v1/account/advance", api.PeriodChange{Period: a.Period, Key: "start"}, nil))
	q, req := x.prepare("gold", 1, "change")
	expect(t, q.Change.Future == 20000 && q.Change.Current == 2000 && q.Change.FutureMonths == 10, "early period overlap %+v", q.Change)
	req.Expires--
	expect(t, errors.Is(x.user.Do(ctx, "POST", "/v1/orders", req, nil), api.Error{Code: "reconfirm"}), "accepted modified time")
}

func TestRenewBalancesAndPlanFlags(t *testing.T) {
	x := sale(t)
	ctx := t.Context()
	x.purchase("silver", 1, "first")
	x.used(125)
	renewal := x.purchase("silver", 1, "renew")
	var a api.Account
	must(t, x.user.Do(ctx, "GET", "/v1/account", nil, &a))
	expect(t, renewal.Quote.Kind == "renew" && a.Used == 125, "renewal wiped usage")
	var p api.OrderPolicy
	must(t, x.admin.Do(ctx, "GET", "/v1/admin/order-policy", nil, &p))
	p.ResetOnRenew = true
	x.adminPost("order-policy", p)
	renewal = x.purchase("silver", 1, "renew2")
	must(t, x.user.Do(ctx, "GET", "/v1/account", nil, &a))
	expect(t, renewal.Quote.ResetOnRenew && a.Used == 0, "renewal not reset")
	q, _ := x.prepare("gold", 1, "preview")
	expect(t, q.Change.Current == 1750 && q.Change.Future == 6000, "renewal over-credit %+v", q.Change)
	product := api.Product{Plan: "gold", Level: 2, Visible: true, Renewable: true, BlockIn: true, Prices: []api.Price{{Months: 1, Amount: 5000}}}
	x.adminPost("products", product)
	expect(t, errors.Is(x.user.Do(ctx, "POST", "/v1/store/quote", api.Cart{Plan: "gold", Months: 1, Action: "purchase"}, nil), api.Error{Code: "change_disabled"}), "block in not enforced")
	product.BlockIn = false
	product.NoCredit = true
	x.adminPost("products", product)
	q, _ = x.prepare("gold", 1, "preview")
	expect(t, q.Change.Method == "none" && q.Credit == 0 && q.Returned == 0, "no_credit not honored")
}

func TestRenewExpiryBoundary(t *testing.T) {
	x := sale(t)
	ctx := t.Context()
	x.purchase("silver", 1, "paid")
	deadline := time.Now().Unix() + 100
	_, err := x.db.Exec(ctx, "UPDATE accounts SET expires=$1 WHERE email=$2", deadline, mail)
	must(t, err)
	q, req := x.prepare("silver", 1, "renew")
	expect(t, q.Kind == "renew" && q.PreviousUntil == deadline && q.EstimatedUntil > deadline, "renewal preview %+v", q)
	o := x.place(req)
	expect(t, o.Expires == deadline, "late payment window")
	must(t, x.svc.Maintain(ctx, deadline))
	_, err = x.db.Exec(ctx, "UPDATE accounts SET expires=$1 WHERE email=$2", time.Now().Unix()-1, mail)
	must(t, err)
	q, _ = x.prepare("silver", 1, "repurchase")
	expect(t, q.Kind == "new" && q.PreviousUntil == 0 && q.EstimatedUntil > deadline, "repurchase preview %+v", q)
	q, _ = x.prepare("gold", 1, "different")
	expect(t, q.Kind == "new" && q.Change == nil && q.Credit == 0, "expired credit")
}

func TestChangePolicyInvalidatesQuote(t *testing.T) {
	x := sale(t)
	ctx := t.Context()
	x.purchase("gold", 1, "source")
	_, req := x.prepare("silver", 1, "before")
	var policy api.OrderPolicy
	must(t, x.admin.Do(ctx, "GET", "/v1/admin/order-policy", nil, &policy))
	policy.Credit = false
	x.adminPost("order-policy", policy)
	expect(t, errors.Is(x.user.Do(ctx, "POST", "/v1/orders", req, nil), api.Error{Code: "reconfirm"}), "accepted stale policy")
	q, _ := x.prepare("silver", 1, "after")
	expect(t, q.Credit == 0 && q.Returned == 0 && q.Payable == 3000, "no credit %+v", q)
}

func TestLegacyTrialFollowedByPaidMonth(t *testing.T) {
	for _, classified := range []bool{false, true} {
		x := sale(t)
		ctx := t.Context()
		end := time.Now().Unix() + 7*86400
		_, err := x.db.Exec(ctx, "UPDATE accounts SET plan_id='silver',period=1,reset_at=$1,expires=$1 WHERE email=$2", end, mail)
		must(t, err)
		o := x.purchase("silver", 1, "first")
		expect(t, o.Quote.Kind == "first" && o.Quote.PreviousUntil == end, "trial is not a paid order")
		_, err = x.db.Exec(ctx, "DELETE FROM order_periods WHERE order_id=$1", o.ID)
		must(t, err)
		_, err = x.db.Exec(ctx, "UPDATE orders SET order_no=NULL,service_until=0,quote=CASE WHEN $2 THEN quote ELSE quote-'kind' END WHERE id=$1", o.ID, classified)
		must(t, err)
		must(t, x.svc.Migrate(ctx))
		must(t, x.svc.Migrate(ctx))
		var from, to int64
		must(t, x.db.QueryRow(ctx, "SELECT starts,ends FROM order_periods WHERE order_id=$1", o.ID).Scan(&from, &to))
		expect(t, from == end && to == o.ServiceUntil, "incorrect period after trial")
		x.used(250)
		q, _ := x.prepare("gold", 1, "preview")
		expect(t, q.Credit == 3000 && q.Change.Future == 3000 && q.Change.Current == 0 && q.Change.FutureMonths == 1, "trial included in valuation %+v", q.Change)
	}
}
func TestMemberOrderCursor(t *testing.T) {
	x := sale(t)
	ctx := t.Context()
	order := x.purchase("silver", 1, "initial")
	expect(t, order.Quote.PlanQuota == 300, "missing saved quota")
	_, e := x.db.Exec(ctx, `INSERT INTO orders(id,account_id,op_key,request_hash,quote,status,created,expires)
 SELECT 'earlier-'||i,id,'history-'||i,'hash','{}','paid',123,124 FROM accounts CROSS JOIN generate_series(1,102) i WHERE email=$1`, mail)
	must(t, e)
	load := func(cursor string) []api.Order {
		t.Helper()
		path := "/v1/orders"
		if cursor != "" {
			path += "/" + cursor + "/older"
		}
		var rows []api.Order
		must(t, x.user.Do(ctx, "GET", path, nil, &rows))
		return rows
	}
	first := load("")
	expect(t, len(first) == 100 && first[0].ID == order.ID, "wrong first page")
	next := load(first[len(first)-1].ID)
	expect(t, len(next) == 3, "older order count %d", len(next))
	all := append(first, next...)
	for i := 2; i < len(all); i++ {
		expect(t, all[i-1].ID < all[i].ID, "cursor copied or skipped a tied row")
	}
	expect(t, len(load(next[2].ID)) == 0 && len(load("missing")) == 0, "invalid/end cursor leaked data")
	const other = "other@example.test"
	x.adminPost("accounts", api.NewAccount{Email: other, Password: pass, Plan: "test", Expires: time.Now().Add(time.Hour).Unix()})
	_, e = x.db.Exec(ctx, `INSERT INTO orders(id,account_id,op_key,request_hash,quote,status,created,expires)
 SELECT 'foreign-id',id,'foreign','hash','{}','paid',124,125 FROM accounts WHERE email=$1`, other)
	must(t, e)
	expect(t, len(load("foreign-id")) == 0, "cross-account cursor accepted")
}
