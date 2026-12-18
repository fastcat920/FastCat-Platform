// Package checkout binds a short checkout link to one pending order. A link
// is a request to start payment, never proof that money was received.
package checkout

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fastcat.local/platform/api"
	"net/url"
	"strings"
)

type Ticket struct {
	Order    string `json:"order"`
	Amount   int64  `json:"amount"`
	Currency string `json:"currency"`
	Until    int64  `json:"until"`
}
type Gateway struct {
	endpoint string
	key      []byte
}

var invalid = errors.New("invalid checkout configuration or ticket")

func New(endpoint string, key []byte) (*Gateway, error) {
	u, e := url.Parse(endpoint)
	if e != nil || len(key) < 32 || len(endpoint) > 320 || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || strings.ContainsAny(endpoint, "#\\\t\n ") || u.String() != endpoint {
		return nil, invalid
	}
	return &Gateway{endpoint, append([]byte(nil), key...)}, nil
}
func (g *Gateway) mac(payload string) []byte {
	h := hmac.New(sha256.New, g.key)
	h.Write([]byte("FastCat checkout v1\n" + g.endpoint + "\n" + payload))
	return h.Sum(nil)
}
func (g *Gateway) Link(order api.Order, now int64) (string, error) {
	if order.State != "pending" || order.Quote.Payable <= 0 || order.Expires <= now || len(order.ID) != 48 {
		return "", invalid
	}
	ticket := Ticket{order.ID, order.Quote.Payable, "CNY", min(order.Expires, now+300)}
	b, _ := json.Marshal(ticket)
	payload := base64.RawURLEncoding.EncodeToString(b)
	return g.endpoint + "?ticket=" + payload + "&mac=" + hex.EncodeToString(g.mac(payload)), nil
}

// Read is for a merchant adapter. Before charging, it must check the order
// is still payable and enforce the order ID as its idempotency key.
func (g *Gateway) Read(link string, now int64) (Ticket, error) {
	if len(link) > 1024 {
		return Ticket{}, invalid
	}
	value, ok := strings.CutPrefix(link, g.endpoint+"?ticket=")
	payload, sig, found := strings.Cut(value, "&mac=")
	mac, e := hex.DecodeString(sig)
	if !ok || !found || e != nil || !hmac.Equal(g.mac(payload), mac) {
		return Ticket{}, invalid
	}
	b, e := base64.RawURLEncoding.DecodeString(payload)
	var t Ticket
	if e != nil || json.Unmarshal(b, &t) != nil || len(t.Order) != 48 || t.Amount <= 0 || t.Currency != "CNY" || t.Until <= now || t.Until > now+300 {
		return Ticket{}, invalid
	}
	return t, nil
}
