package control_test

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"testing"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/checkout"
	"fastcat.local/platform/sdk/client"
)

func (f *fixture) payment(t *testing.T, p api.Payment, key []byte) int {
	t.Helper()
	body, e := json.Marshal(p)
	if e != nil {
		t.Error(e)
		return 0
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("FastCat payment v1\n"))
	mac.Write(body)
	c := client.Client{Base: f.admin.Base, HTTP: f.admin.HTTP}
	req, e := c.Request(t.Context(), "POST", "/v1/payments/callback", p)
	if e != nil {
		t.Error(e)
		return 0
	}
	req.Header.Set("X-FCP-Payment", hex.EncodeToString(mac.Sum(nil)))
	resp, e := c.HTTP.Do(req)
	if e != nil {
		t.Error(e)
		return 0
	}
	resp.Body.Close()
	return resp.StatusCode
}
func concurrent(t *testing.T, n int, fn func() error) {
	t.Helper()
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			if e := fn(); e != nil {
				t.Error(e)
			}
		})
	}
	wg.Wait()
}

func TestStoreLifecycle(t *testing.T) {
	ctx := t.Context()
	now := time.Now().Unix()
	f := newFixture(t, time.Minute)
	k := secureRandom(32)
	f.svc.PaymentKey = k
	f.svc.Gateway, _ = checkout.New("https://pay.example.invalid/checkout", k)
	f.svc.SignupPlan = "test"
	admin := func(path string, v, out any) { t.Helper(); must(t, f.admin.Do(ctx, "POST", "/v1/admin/"+path, v, out)) }
	inviter := f.device(t)
	_, e := inviter.Login(ctx, mail, pass, "inviter")
	must(t, e)
	wallet := func(c client.Client) api.Wallet {
		var w api.Wallet
		must(t, c.Do(ctx, "GET", "/v1/wallet", nil, &w))
		return w
	}
	admin("benefits", api.Benefits{Email: mail, ReferralBP: 2000}, nil)
	w := wallet(inviter)
	const user = "buyer@example.invalid"
	c := f.device(t)
	must(t, c.Do(ctx, "POST", "/v1/auth/register", api.Signup{Email: user, Password: pass, Invite: w.Code}, nil))
	_, e = c.Login(ctx, user, pass, "buyer")
	must(t, e)
	referrals := func(who client.Client, valid bool) {
		t.Helper()
		var page api.InvitePage
		must(t, who.Do(ctx, "POST", "/v1/wallet/invites", api.InviteQuery{Page: 1}, &page))
		expect(t, len(page.Items) == 1 && !page.More && page.Items[0].Email == "bu***er@example.invalid" && page.Items[0].Registered >= now && page.Items[0].Valid == valid, "bad masked referral %+v", page)
	}
	referrals(inviter, false)
	var other api.InvitePage
	must(t, c.Do(ctx, "POST", "/v1/wallet/invites", api.InviteQuery{Page: 1}, &other))
	expect(t, len(other.Items) == 0, "invitee saw another account")
	admin("plans", api.Plan{ID: "pro", Name: "Pro", Quota: 10000, Devices: 2}, nil)
	p := api.Product{Plan: "pro", Visible: true, Renewable: true, Advance: true, Prices: []api.Price{{Months: 12, Amount: 15960}, {Months: 1, Amount: 1900}, {Months: 0, Amount: 99}}}
	f.backupLine(t, "pro")
	admin("products", p, nil)
	var catalog []api.CatalogItem
	must(t, c.Do(ctx, "GET", "/v1/store", nil, &catalog))
	expect(t, len(catalog) == 1 && catalog[0].Name == "Pro", "product %+v", catalog)
	cart := api.Cart{Action: "purchase", Months: 12, Plan: "pro"}
	prepare := func(key string, cart api.Cart) api.Checkout {
		var q api.Quote
		must(t, c.Do(ctx, "POST", "/v1/store/quote", cart, &q))
		return api.Checkout{Cart: cart, Expected: q.Version, Key: key, Expires: q.ValidUntil}
	}
	place := func(req api.Checkout) api.Order {
		t.Helper()
		var o api.Order
		must(t, c.Do(ctx, "POST", "/v1/orders", req, &o))
		return o
	}
	stale := prepare("stale", cart)
	admin("benefits", api.Benefits{Email: user, MemberBP: 1000}, nil)
	expect(t, errors.Is(c.Do(ctx, "POST", "/v1/orders", stale, nil), api.Error{Code: "reconfirm"}), "outdated quote accepted")
	award := api.Award{Email: user, Coupon: api.Coupon{ID: "first", FirstOnly: true, Title: "welcome", Plan: "pro", Stackable: true, From: now - 60, Until: now + 800, Discount: api.Discount{Type: "amount", Value: 960}}}
	wrong := award
	wrong.Email = ""
	expect(t, f.admin.Do(ctx, "POST", "/v1/admin/coupons", wrong, nil) != nil, "unspecified recipient allowed")
	admin("coupons", award, nil)
	var gift api.Gift
	admin("gifts", api.Gift{Amount: 3500, Until: now + 3600}, &gift)
	concurrent(t, 8, func() error { return c.Do(ctx, "POST", "/v1/wallet/redeem", api.Code{Code: gift.Code}, nil) })
	expect(t, wallet(c).Balance == 3500, "gift repeated")
	expect(t, inviter.Do(ctx, "POST", "/v1/wallet/redeem", api.Code{Code: gift.Code}, nil) != nil, "reused gift")
	cancelled := place(prepare("cancel", cart))
	expect(t, wallet(c).Balance == 0, "balance not reserved")
	concurrent(t, 4, func() error { return c.Do(ctx, "POST", "/v1/orders/"+cancelled.ID+"/cancel", nil, nil) })
	expect(t, wallet(c).Balance == 3500, "cancel refund")
	expiring := place(prepare("timeout", cart))
	must(t, f.svc.Maintain(ctx, expiring.Expires+1))
	expect(t, wallet(c).Balance == 3500, "timeout refund")
	req := prepare("checkout", cart)
	concurrent(t, 8, func() error { return c.Do(ctx, "POST", "/v1/orders", req, nil) })
	pending := place(req)
	expect(t, pending.Quote.Coupon == 960 && pending.Quote.Member == 1596 && pending.Quote.Payable == 9904 && pending.State == "pending", "checkout %+v", pending)
	var handoff api.Order
	must(t, c.Do(ctx, "POST", "/v1/orders/"+pending.ID+"/pay", nil, &handoff))
	ticket, e := f.svc.Gateway.Read(handoff.CheckoutURL, time.Now().Unix())
	must(t, e)
	expect(t, ticket.Order == pending.ID && ticket.Amount == 9904 && handoff.State == "pending", "pending redirect")
	expect(t, errors.Is(inviter.Do(ctx, "POST", "/v1/orders/"+pending.ID+"/pay", nil, nil), api.Error{Code: "not_found"}), "foreign order must not revoke the session")
	altered := req
	altered.Cart.Months = 1
	expect(t, c.Do(ctx, "POST", "/v1/orders", altered, nil) != nil, "idempotency payload changed")
	pay := api.Payment{Reference: "fixture-1", Order: pending.ID, Amount: 9904, Currency: "CNY", Timestamp: now}
	expect(t, f.payment(t, pay, secureRandom(32)) == 401, "bad signature accepted")
	under := pay
	under.Amount--
	expect(t, f.payment(t, under, k) == 409, "amount mismatch accepted")
	concurrent(t, 12, func() error {
		if f.payment(t, pay, k) != http.StatusOK {
			return errors.New("concurrent callback")
		}
		return nil
	})
	expect(t, place(req).State == "paid", "not settled")
	var coupons []api.WalletCoupon
	must(t, c.Do(ctx, "GET", "/v1/coupons", nil, &coupons))
	expect(t, len(coupons) == 1 && coupons[0].State == "used", "coupon not consumed")
	referrals(inviter, true)
	w = wallet(inviter)
	expect(t, w.Invited == 1 && w.Valid == 1 && w.Commission == 2681, "commission %+v", w)
	mv := api.Movement{Key: "transfer", Amount: 200}
	concurrent(t, 5, func() error { return inviter.Do(ctx, "POST", "/v1/wallet/transfer", mv, nil) })
	w = wallet(inviter)
	expect(t, w.Commission == 2481 && w.Balance == 200, "transfer %+v", w)
	mv = api.Movement{Key: "withdraw", Amount: 1300, Method: "manual", Destination: "test-only"}
	concurrent(t, 4, func() error { return inviter.Do(ctx, "POST", "/v1/wallet/withdraw", mv, nil) })
	expect(t, wallet(inviter).Commission == 1181, "withdrawal hold")
	var withdrawals []api.Withdrawal
	must(t, inviter.Do(ctx, "GET", "/v1/wallet/withdrawals", nil, &withdrawals))
	expect(t, len(withdrawals) == 1, "duplicate withdrawals")
	var queue []struct {
		Suffix      string `json:"suffix"`
		State       string `json:"state"`
		Destination string `json:"destination"`
	}
	admin("withdrawals/search", map[string]string{"state": "requested"}, &queue)
	expect(t, len(queue) == 1 && queue[0].Suffix == "only" && queue[0].Destination == "", "unsafe review list %v", queue)
	expect(t, f.admin.Do(ctx, "POST", "/v1/admin/withdrawals/"+withdrawals[0].ID, api.Decision{Amount: mv.Amount}, nil) != nil, "missing reason")
	expect(t, f.admin.Do(ctx, "POST", "/v1/admin/withdrawals/"+withdrawals[0].ID, api.Decision{Approve: true, Amount: 1}, nil) != nil, "incorrect amount")
	for range 2 {
		admin("withdrawals/"+withdrawals[0].ID, api.Decision{Approve: false, Amount: mv.Amount, Reason: "test decline"}, nil)
	}
	expect(t, wallet(inviter).Commission == 2481, "decline refund")
	p.Visible = false
	admin("products", p, nil)
	expect(t, inviter.Do(ctx, "POST", "/v1/store/quote", cart, nil) != nil, "hidden plan available to others")
	deposit := place(prepare("topup", api.Cart{Action: "deposit", Amount: 5000}))
	topup := api.Payment{Reference: pay.Reference, Order: deposit.ID, Amount: 5000, Currency: "CNY", Timestamp: now}
	expect(t, f.payment(t, topup, k) == 409 && wallet(c).Balance == 0, "payment ref reused")
	topup.Reference = "topup"
	expect(t, f.payment(t, topup, k) == 200 && wallet(c).Balance == 5000, "topup failed")
	account := func() api.Account { var a api.Account; must(t, c.Do(ctx, "GET", "/v1/account", nil, &a)); return a }
	a := account()
	_, e = f.db.Exec(ctx, "UPDATE accounts SET used=9500 WHERE email=$1", user)
	must(t, e)
	cart.Months = 1
	o := place(prepare("renew", cart))
	b := account()
	expect(t, o.State == "paid" && o.Quote.Payable == 0 && b.Expires > a.Expires && b.Used == 9500, "renewal %+v", b)
	referrals(inviter, true)
	expect(t, wallet(inviter).Valid == 1, "renewal counted twice")
	var public []api.PublicPlan
	must(t, c.Do(ctx, "GET", "/v1/public/store", nil, &public))
	expect(t, len(public) == 0, "private product shown on website")
	catalog = nil
	must(t, c.Do(ctx, "GET", "/v1/store", nil, &catalog))
	expect(t, len(catalog) == 1 && !catalog[0].Visible && catalog[0].Offer.Periods[0].Months == 1, "hidden renewal lost")
	advance := api.PeriodChange{Period: b.Period, Key: "advance"}
	for range 2 {
		must(t, c.Do(ctx, "POST", "/v1/account/advance", advance, nil))
	}
	b = account()
	expect(t, b.Period == a.Period+1 && b.Used == 0, "period %+v", b)
	_, e = f.db.Exec(ctx, "UPDATE accounts SET used=5000 WHERE email=$1", user)
	must(t, e)
	expect(t, c.Do(ctx, "POST", "/v1/store/quote", api.Cart{Plan: "pro", Action: "reset"}, nil) != nil, "retired reset accepted")
	a = account()
	expect(t, a.Used == 5000 && a.Expires == b.Expires, "unexpected reset %+v", a)
	var mismatch int
	must(t, f.db.QueryRow(ctx, `SELECT count(*) FROM accounts a WHERE balance<>COALESCE((SELECT SUM(delta) FROM money_ledger WHERE account_id=a.id AND pocket='balance'),0)
 OR commission<>COALESCE((SELECT SUM(delta) FROM money_ledger WHERE account_id=a.id AND pocket='commission'),0)`).Scan(&mismatch))
	expect(t, mismatch == 0, "ledger mismatch")
	t.Log("annual 15960 - member 1596 - coupon 960 - wallet 3500 = 9904; commission 2681; ledger mismatch", mismatch)
}
