package operations

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"fastcat.local/platform/api"
)

func TestNotification(t *testing.T) {
	ctx := context.Background()
	key := make([]byte, 32)
	rand.Read(key)
	n := api.Notice{ID: "event", Topic: "message", Audience: "support", Ref: "msg"}
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/trap" {
			t.Error("redirect followed")
			return
		}
		b, _ := io.ReadAll(r.Body)
		var v api.Notice
		mac := hmac.New(sha256.New, key)
		fmt.Fprintf(mac, "FastCat notice v1\n%s\n", r.Header.Get("X-FCP-Time"))
		mac.Write(b)
		got, e := hex.DecodeString(r.Header.Get("X-FCP-Signature"))
		if e != nil || json.Unmarshal(b, &v) != nil || v != n || !hmac.Equal(mac.Sum(nil), got) || r.Header.Get("Idempotency-Key") != v.ID || r.Header.Get("Authorization") != "" {
			t.Error("invalid delivery")
		}
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "/trap", 307)
			return
		}
		w.WriteHeader(204)
	}))
	defer s.Close()
	for _, url := range []string{"http://example.invalid", "https://user@host", "https://host?token=test"} {
		if _, e := NewWebhook(url, key, nil); e == nil {
			t.Fatal("endpoint")
		}
	}
	h, e := NewWebhook(s.URL, key, s.Client().Transport)
	if e != nil {
		t.Fatal(e)
	}
	if e = h.Send(ctx, n); e != nil {
		t.Fatal(e)
	}
	h.url += "/redirect"
	if h.Send(ctx, n) == nil {
		t.Fatal("redirect accepted")
	}
}
func TestCatalog(t *testing.T) {
	for k, v := range map[string]string{"host": "192.0.2.1", "dns": "192.0.2.1", "gtm": "192.0.2.1,2001:db8::1", "security_group": "ingress", "certificate": "tls.example.invalid", "bucket": "archive", "vpc": "10.1.2.0/24"} {
		name := "asset"
		if k == "dns" || k == "gtm" {
			name = "a.example.invalid"
		}
		s := api.ResourceSpec{Account: "demo", Provider: "lab", Kind: k, Region: "lab", Name: name, Value: v, Expires: 3600}
		if _, ok := Quote(s, true, 10); !ok {
			t.Fatal(k)
		}
		if _, ok := Quote(s, true, 4000); ok {
			t.Fatal("expired", k)
		}
		s.Value = "invalid command"
		if _, ok := Quote(s, true, 10); ok {
			t.Fatal("invalid value", k)
		}
	}
}
