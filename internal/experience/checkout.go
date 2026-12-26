package experience

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/control"
	"fastcat.local/platform/internal/testenv"
	"fastcat.local/platform/sdk/client"
)

// This provider only exists inside a disposable experience database. The
// production server never registers this code, including in debug builds.
func enablePayment(s *control.Server, m *http.ServeMux) {
	s.PaymentKey = []byte(testenv.Random(32))
	s.SignupPlan = "starter"
	s.BeginPayment = func(ctx context.Context, o api.Order) error {
		raw, _ := json.Marshal(api.Payment{Amount: o.Quote.Payable, Currency: "CNY", Reference: "lab-" + o.ID, Order: o.ID, Timestamp: time.Now().Unix()})
		sig := hmac.New(sha256.New, s.PaymentKey)
		sig.Write([]byte("FastCat payment v1\n"))
		sig.Write(raw)
		req := httptest.NewRequestWithContext(ctx, "POST", "/v1/payments/callback", bytes.NewReader(raw))
		req.Header.Set("X-FCP-Payment", hex.EncodeToString(sig.Sum(nil)))
		w := httptest.NewRecorder()
		m.ServeHTTP(w, req)
		if w.Code != 200 {
			return errors.New("isolated payment declined")
		}
		return nil
	}
}
func seed(ctx context.Context, c client.Client, email string) error {
	until := time.Now().Add(30 * 24 * time.Hour).Unix()
	for _, v := range []struct {
		path string
		body any
	}{
		{"plans", api.Plan{ID: "starter", Name: "未开通", Devices: 2, Quota: 1}},
		{"products", api.Product{Plan: "pair", Visible: true, Renewable: true, Advance: true, Description: "每月 100 GB，按开通日重置。可在多台设备上使用。", Prices: []api.Price{{Months: 1, Amount: 1900}, {Months: 3, Amount: 5130}, {Months: 6, Amount: 9120}, {Months: 12, Amount: 15960}, {Months: 0, Amount: 600}}}},
		{"benefits", api.Benefits{Email: email, ReferralBP: 2000}},
		{"coupons", api.Award{Email: email, Coupon: api.Coupon{ID: "welcome", Title: "新人首单九折", FirstOnly: true, Stackable: true, Discount: api.Discount{Type: "percent", Value: 1000}, Until: until}}},
	} {
		if e := c.Do(ctx, "POST", "/v1/admin/"+v.path, v.body, nil); e != nil {
			return e
		}
	}
	return nil
}
