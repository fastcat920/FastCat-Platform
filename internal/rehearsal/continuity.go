package rehearsal

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/cutover"
	"fastcat.local/platform/internal/experience"
	"fastcat.local/platform/internal/testenv"
	"fastcat.local/platform/sdk/client"
)

// Different rates on the same line across waves catch both raw-byte
// accounting and retrospective charging at today's rate.
func setWaveRate(ctx context.Context, sc experience.Scene, rate int64) error {
	var v api.NetworkInventory
	if err := sc.Admin.Do(ctx, "GET", "/v1/admin/network", nil, &v); err != nil {
		return err
	}
	for _, l := range v.Lines {
		if l.ID == "pair" {
			p := l.LineSettings
			p.RateBP = rate
			return sc.Admin.Do(ctx, "POST", "/v1/admin/lines/pair/settings", p, nil)
		}
	}
	return errors.New("missing lab line")
}

func newSeat(ctx context.Context, sc experience.Scene) (client.Client, error) {
	u := api.StaffWrite{Name: "Test seat", Email: "handoff@example.invalid", Role: "support", Password: testenv.Random(20)}
	if err := sc.Admin.Do(ctx, "POST", "/v1/admin/staff", u, nil); err != nil {
		return client.Client{}, err
	}
	k, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if e != nil {
		return client.Client{}, e
	}
	seat := client.Client{HTTP: sc.Admin.HTTP, Base: sc.Admin.Base, Key: key{k}}
	pub, e := seat.Key.PublicKey()
	if e != nil {
		return client.Client{}, e
	}
	var auth api.StaffAuth
	if e = seat.Do(ctx, "POST", "/v1/staff/login", api.Login{Name: "seat", Email: u.Email, Password: u.Password, Public: pub}, &auth); e != nil {
		return client.Client{}, e
	}
	seat.Token = auth.Token
	return seat, nil
}

func caseWorkflow(ctx context.Context, c, seat client.Client, m cutover.Manager, batch string, a cutover.Member) error {
	var t api.Thread
	if err := c.Do(ctx, "GET", "/v1/support/status", nil, &t); err != nil {
		return err
	}
	route := "/v1/admin/support/" + t.ID + "/"
	if err := seat.Do(ctx, "POST", route+"claim", nil, nil); err != nil {
		return err
	}
	// Exercise archived records from pre-chat deployments independently
	// from the live, conversation-only support API.
	if _, err := m.DB.Exec(ctx, `INSERT INTO support_tickets(id,thread_id,topic,urgent,opened,opened_by)
    SELECT $1,id,'billing',true,$3,assigned FROM support_threads WHERE id=$2`, "legacy-"+a.ID, t.ID, time.Now().Unix()); err != nil {
		return err
	}
	if _, e := m.Audit(ctx, batch, a.Wave); !errors.Is(e, cutover.ErrHold) {
		return fmt.Errorf("open case fence: %v", e)
	}
	if _, err := m.DB.Exec(ctx, `UPDATE support_tickets SET resolved=$1,resolved_by=opened_by WHERE id=$2`, time.Now().Unix(), "legacy-"+a.ID); err != nil {
		return err
	}
	return seat.Do(ctx, "POST", route+"close", nil, nil)
}

func campaign(ctx context.Context, sc experience.Scene, a cutover.Member) error {
	now := time.Now().Unix()
	offer := api.CouponBatch{Key: "delivery-" + a.ID, Scope: "emails", Emails: []string{a.Email}, Offer: api.Coupon{Title: "验收券", From: now, Until: now + 3600, Discount: api.Discount{Type: "amount", Value: 15}}}
	var r api.BatchReview
	if err := sc.Admin.Do(ctx, "POST", "/v1/admin/campaigns/preview", offer, &r); err != nil {
		return err
	}
	if r.Count != 1 {
		return errors.New("wrong coupon audience")
	}
	for range 2 {
		if err := sc.Admin.Do(ctx, "POST", "/v1/admin/campaigns/issue", api.BatchApproval{Batch: offer, Review: r}, nil); err != nil {
			return err
		}
	}
	return nil
}

// A simulated full refund should have zero net impact on the balance.
// Its two ledger entries, provider decision and replay protection must survive.
func returnedDeposit(ctx context.Context, sc experience.Scene, c client.Client, a cutover.Member) error {
	in := api.Cart{Action: "deposit", Amount: 900}
	var q api.Quote
	if err := c.Do(ctx, "POST", "/v1/store/quote", in, &q); err != nil {
		return err
	}
	var o api.Order
	if err := c.Do(ctx, "POST", "/v1/orders", api.Checkout{Cart: in, Key: "refund-" + a.ID, Expected: q.Version, Expires: q.ValidUntil}, &o); err != nil {
		return err
	}
	if err := c.Do(ctx, "POST", "/v1/orders/"+o.ID+"/pay", nil, nil); err != nil {
		return err
	}
	r := api.Refund{Reference: "refund-" + a.ID, Payment: "lab-" + o.ID, Order: o.ID, Currency: "CNY", Amount: 900, Timestamp: time.Now().Unix()}
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	sig := hmac.New(sha256.New, sc.API.PaymentKey)
	sig.Write([]byte("FastCat refund v1\n"))
	sig.Write(b)
	cl := client.Client{HTTP: sc.Admin.HTTP, Base: sc.Admin.Base}
	for range 2 {
		req, err := cl.Request(ctx, "POST", "/v1/payments/refund", r)
		if err != nil {
			return err
		}
		req.Header.Set("X-FCP-Payment", hex.EncodeToString(sig.Sum(nil)))
		resp, err := cl.HTTP.Do(req)
		if err != nil {
			return err
		}
		resp.Body.Close()
		if resp.StatusCode != 200 {
			return fmt.Errorf("refund HTTP %d", resp.StatusCode)
		}
	}
	return nil
}

// Check actual records in the independent return payload, not only account totals.
func checkAdditions(packet cutover.Bundle, rate int64) error {
	found := 0
	for _, r := range packet.Rows {
		if len(r.Data) == 0 {
			return cutover.ErrMismatch
		}
		var d struct{ Refunds, Campaigns, Tickets, Metering, Carry []json.RawMessage }
		if e := json.Unmarshal(r.Data, &d); e != nil {
			return e
		}
		if len(d.Refunds)+len(d.Campaigns)+len(d.Tickets)+len(d.Metering)+len(d.Carry) == 0 {
			continue
		}
		if len(d.Refunds) != 1 || len(d.Campaigns) != 1 || len(d.Tickets) != 1 || (rate != 10000) != (len(d.Metering) > 0) || (rate*3072%10000 != 0) != (len(d.Carry) > 0) {
			return errors.New("missing post-migration records")
		}
		found++
	}
	if found != 1 {
		return cutover.ErrMismatch
	}
	return nil
}
