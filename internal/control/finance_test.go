package control_test

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/client"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestScopedCouponBatch(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	now := time.Now().Unix()
	admin := func(url string, p any, out any) error { return f.admin.Do(ctx, "POST", "/v1/admin/"+url, p, out) }
	must(t, admin("accounts", api.NewAccount{Email: "next@example.invalid", Password: pass, Plan: "test", Expires: now + 10000}, nil))
	b := api.CouponBatch{Key: "special-1", Scope: "emails", Emails: []string{mail, strings.ToUpper(mail)}, Offer: api.Coupon{Title: "July", From: now, Until: now + 3600, Discount: api.Discount{Type: "percent", Value: 1000}}}
	var r api.BatchReview
	preview := func(v api.CouponBatch) error { return admin("campaigns/preview", v, &r) }
	submit := func(v api.CouponBatch, r api.BatchReview) error {
		return admin("campaigns/issue", api.BatchApproval{Batch: v, Review: r}, nil)
	}
	for _, v := range []api.CouponBatch{
		{Key: b.Key, Scope: "emails", Offer: b.Offer}, {Key: b.Key, Scope: "segment", Offer: b.Offer}, {Key: b.Key, Scope: "all", Emails: b.Emails, Offer: b.Offer}, {Key: b.Key, Scope: "emails", Emails: []string{mail, "bad"}, Offer: b.Offer},
	} {
		expect(t, preview(v) != nil, "bad scope accepted")
	}
	v := b
	v.Emails = []string{mail, "missing@example.invalid"}
	must(t, preview(v))
	expect(t, r.Count == 1 && r.Requested == 2 && submit(v, r) != nil, "partial delivery")
	must(t, preview(b))
	expect(t, r.Count == 1 && r.Requested == 1, "wrong audience")
	author, _ := f.staffAccount(t, "money", "finance")
	expect(t, author.Do(ctx, "POST", "/v1/admin/campaigns/issue", api.BatchApproval{Batch: b, Review: r}, nil) != nil, "reused approval")
	var malformed = b
	malformed.Offer.Title = "Changed"
	expect(t, submit(malformed, r) != nil, "changed offer")
	concurrent(t, 4, func() error { return submit(b, r) })
	var n int
	must(t, f.db.QueryRow(ctx, "SELECT count(*) FROM coupons c JOIN accounts a ON a.id=c.account_id WHERE a.email=$1 AND c.id=c.data->>'id'", mail).Scan(&n))
	expect(t, n == 1, "wrong coupons %d", n)
	v = b
	v.Scope = "segment"
	v.State = "active"
	v.Plan = "test"
	v.Emails = nil
	v.Key = "special-2"
	_, e := f.db.Exec(ctx, "UPDATE accounts SET suspended=true WHERE email<>$1", mail)
	must(t, e)
	must(t, preview(v))
	expect(t, r.Count == 1, "wrong filter")
	_, e = f.db.Exec(ctx, "UPDATE accounts SET suspended=NOT suspended")
	must(t, e)
	expect(t, submit(v, r) != nil, "identity change with unchanged count")
	must(t, preview(v))
	must(t, submit(v, r))
	v.Key = "all"
	v.State = ""
	v.Plan = ""
	v.Scope = "all"
	must(t, preview(v))
	expect(t, r.Count == 1, "suspended account eligible")
	var list []api.BatchReceipt
	must(t, f.admin.Do(ctx, "GET", "/v1/admin/campaigns", nil, &list))
	expect(t, len(list) == 2 && list[0].Count == 1, "delivery receipts")
}

func TestReconcileCompleteScope(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	list := []api.CashRow{}
	for i := 0; i < 230; i++ {
		list = append(list, api.CashRow{Kind: "payment", Reference: fmt.Sprintf("ref-%d", i), Order: "unknown", Amount: 10})
	}
	var out api.Reconciliation
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/reconcile", map[string]any{"from": 1, "until": 100, "currency": "CNY", "entries": list, "full": true}, &out))
	expect(t, out.Differences == 230 && len(out.Items) == 230, "lost differences %d / %d", len(out.Items), out.Differences)
	_, err := f.db.Exec(ctx, `INSERT INTO orders(id,account_id,op_key,request_hash,quote,status,created,expires) SELECT 'related',id,'first','h','{}','paid',1,2 FROM accounts WHERE email=$1`, mail)
	must(t, err)
	_, err = f.db.Exec(ctx, `INSERT INTO refunds(reference,order_id,amount,state,created) VALUES('refund-key','related',100,'review',1);
 INSERT INTO money_ledger(account_id,pocket,delta,after_value,event,reference,created) SELECT account_id,'balance',-100,0,'refund','refund-key',1 FROM orders WHERE id='related';
 INSERT INTO money_ledger(account_id,pocket,delta,after_value,event,reference,created) SELECT account_id,'commission',-50,0,'withdraw','related',1 FROM orders WHERE id='related'`)
	must(t, err)
	var data struct {
		Total int
		Rows  []struct {
			OrderID  string `json:"order_id"`
			RefundID string `json:"refund_id"`
		}
	}
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/ledger", map[string]string{"reference": "related", "source": "order"}, &data))
	expect(t, data.Total == 1 && len(data.Rows) == 1 && data.Rows[0].OrderID == "related" && data.Rows[0].RefundID == "refund-key", "mistaken ledger %+v", data)
}
func TestRefundAndReconcile(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	now := time.Now().Unix()
	c := f.device(t)
	_, err := c.Login(ctx, mail, pass, "buyer")
	must(t, err)
	k := secureRandom(32)
	f.svc.PaymentKey = k
	place := func(cart api.Cart, key string) api.Order {
		var q api.Quote
		var order api.Order
		must(t, c.Do(ctx, "POST", "/v1/store/quote", cart, &q))
		must(t, c.Do(ctx, "POST", "/v1/orders", api.Checkout{Cart: cart, Key: key, Expected: q.Version, Expires: q.ValidUntil}, &order))
		expect(t, f.payment(t, api.Payment{Order: order.ID, Amount: q.Payable, Reference: key, Currency: "CNY", Timestamp: now}, k) == 200, "payment %s %d", key, q.Payable)
		return order
	}
	deposit := place(api.Cart{Action: "deposit", Amount: 5000}, "pay1")
	refund := func(r api.Refund, scope string) int {
		body, e := json.Marshal(r)
		if e != nil {
			t.Error(e)
			return 0
		}
		mac := hmac.New(sha256.New, k)
		mac.Write([]byte("FastCat " + scope + " v1\n"))
		mac.Write(body)
		got := client.Client{Base: f.admin.Base, HTTP: f.admin.HTTP}
		req, e := got.Request(ctx, "POST", "/v1/payments/refund", r)
		if e != nil {
			t.Error(e)
			return 0
		}
		req.Header.Set("X-FCP-Payment", hex.EncodeToString(mac.Sum(nil)))
		resp, e := got.HTTP.Do(req)
		if e != nil {
			t.Error(e)
			return 0
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	r := api.Refund{Reference: "r1", Payment: "pay1", Order: deposit.ID, Currency: "CNY", Amount: 2300, Timestamp: now}
	expect(t, refund(r, "payment") == 401, "used payment signature for refund")
	concurrent(t, 6, func() error {
		if got := refund(r, "refund"); got != 200 {
			return fmt.Errorf("refund %d", got)
		}
		return nil
	})
	changed := r
	changed.Amount = 2299
	expect(t, refund(changed, "refund") == 409, "changed amount")
	changed.Reference = "another"
	changed.Amount = 2701
	expect(t, refund(changed, "refund") == 409, "over refund")
	var result api.Order
	must(t, c.Do(ctx, "GET", "/v1/orders/"+deposit.ID, nil, &result))
	expect(t, result.Refunded == 2300 && result.State == "paid", "incorrect paid history")
	var wallet api.Wallet
	must(t, c.Do(ctx, "GET", "/v1/wallet", nil, &wallet))
	expect(t, wallet.Balance == 2700, "incorrect wallet %d", wallet.Balance)
	fin, _ := f.staffAccount(t, "fin", "finance")
	in := api.CashStatement{From: now - 10, Until: now + 600, Currency: "CNY", Entries: []api.CashRow{{Kind: "payment", Reference: "pay1", Order: r.Order, Amount: 5000}, {Kind: "refund", Reference: "r1", Order: r.Order, Amount: 2300}}}
	var rep api.Reconciliation
	submit := func(v api.CashStatement) error { return fin.Do(ctx, "POST", "/v1/admin/reconcile", v, &rep) }
	must(t, submit(in))
	expect(t, rep.Matched == 2 && rep.Reported == 2700 && rep.Differences == 0 && rep.LedgerErrors == 0, "reconcile %+v", rep)
	in.Entries[0].Order, in.Entries[1].Order = deposit.Number, deposit.Number
	must(t, submit(in))
	expect(t, rep.Matched == 2 && rep.Differences == 0, "public receipts in cash statement %+v", rep)
	in.Entries = append(in.Entries, in.Entries[0])
	expect(t, submit(in) != nil, "duplicate statement accepted")
	in.Entries = in.Entries[:2]
	in.Entries[0].Amount++
	in.Entries[1].Reference = "other"
	must(t, submit(in))
	expect(t, rep.Differences == 3, "lost mismatches %+v", rep)
	f.backupLine(t, "test")
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/products", api.Product{Plan: "test", Visible: true, Renewable: true, Prices: []api.Price{{Months: 1, Amount: 4500}}}, nil))
	purchase := place(api.Cart{Action: "purchase", Plan: "test", Months: 1}, "pay2")
	expect(t, purchase.Quote.Payable == 1800, "balance not applied")
	r.Reference = "short"
	r.Amount = 2700
	expect(t, refund(r, "refund") == 200, "insufficient wallet")
	r.Order = purchase.ID
	r.Payment = "pay2"
	r.Reference = "service"
	r.Amount = 1800
	expect(t, refund(r, "refund") == 200, "purchase")
	var queue []api.RefundReview
	must(t, fin.Do(ctx, "GET", "/v1/admin/refunds", nil, &queue))
	expect(t, len(queue) == 3 && queue[0].State == "review", "review queue")
	decision := api.RefundDecision{Disposition: "preserved", Reason: "provider confirmed, retain access"}
	path := "/v1/admin/refunds/service"
	expect(t, fin.Do(ctx, "POST", path, decision, nil) != nil, "finance self-approval")
	for range 2 {
		must(t, f.admin.Do(ctx, "POST", path, decision, nil))
	}
	decision.Disposition = "debited"
	expect(t, f.admin.Do(ctx, "POST", "/v1/admin/refunds/short", decision, nil) != nil, "negative balance")
	decision.Disposition = "absorbed"
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/refunds/short", decision, nil))
	must(t, submit(in))
	expect(t, rep.LedgerErrors == 0 && rep.PendingReviews == 0 && rep.Refunds == 6800, "review totals %+v", rep)
	_, err = f.db.Exec(ctx, "UPDATE money_ledger SET after_value=after_value+1 WHERE event='refund'")
	must(t, err)
	must(t, submit(in))
	expect(t, rep.LedgerErrors == 1, "ledger drift not detected")
}
