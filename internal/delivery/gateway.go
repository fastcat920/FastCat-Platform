// Package delivery sends bounded JSON to an operator-configured HTTPS endpoint.
// No browser, automatic redirects, service discovery or credentials in URLs.
package delivery

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fastcat.local/platform/internal/strictjson"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type Gateway struct {
	url, token string
	client     http.Client
}

var ErrDelivery = errors.New("delivery not acknowledged")

func New(endpoint, token string) (*Gateway, error) {
	u, e := url.Parse(endpoint)
	if e != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" || u.RawQuery != "" || u.ForceQuery || len(token) < 32 || len(token) > 256 || strings.ContainsAny(token, " \t\r\n") {
		return nil, errors.New("invalid delivery endpoint or token")
	}
	return &Gateway{url: u.String(), token: token, client: http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}
func (g *Gateway) Send(ctx context.Context, key string, body any) error {
	return g.request(ctx, key, body, nil)
}
func (g *Gateway) Compose(ctx context.Context, title, body string) (string, error) {
	var nonce [16]byte
	if _, e := rand.Read(nonce[:]); e != nil {
		return "", ErrDelivery
	}
	var reply struct {
		Text string `json:"text"`
	}
	if err := g.request(ctx, hex.EncodeToString(nonce[:]), map[string]string{"title": title, "guide": body}, &reply); err != nil {
		return "", err
	}
	return reply.Text, nil
}
func (g *Gateway) request(ctx context.Context, key string, body, result any) error {
	b, e := json.Marshal(body)
	if e != nil || len(b) > 1<<20 {
		return ErrDelivery
	}
	req, e := http.NewRequestWithContext(ctx, http.MethodPost, g.url, bytes.NewReader(b))
	if e != nil {
		return ErrDelivery
	}
	req.Header.Set("Authorization", "Bearer "+g.token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", key)
	resp, e := g.client.Do(req)
	if e != nil {
		return ErrDelivery
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return ErrDelivery
	}
	if result == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return nil
	}
	raw, e := io.ReadAll(io.LimitReader(resp.Body, 8193))
	if e != nil || strictjson.Decode(raw, result, 8192) != nil {
		return ErrDelivery
	}
	return nil
}
