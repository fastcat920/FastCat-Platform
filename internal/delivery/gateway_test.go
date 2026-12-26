package delivery

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestDelivery(t *testing.T) {
	token := strings.Repeat("x", 32)
	for _, url := range []string{"http://example.invalid", "https://example.invalid/?secret=test", "https://token@example.invalid", "https://example.invalid/#fragment"} {
		if _, err := New(url, token); err == nil {
			t.Fatal(url)
		}
	}
	var calls atomic.Int64
	h := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" || r.Header.Get("Authorization") != "Bearer "+token || r.Header.Get("Idempotency-Key") != "test" {
			t.Error("misrouted")
			http.Error(w, "invalid", 400)
			return
		}
		switch calls.Add(1) {
		case 1:
			http.Redirect(w, r, "/private", 307)
		case 2:
			http.Error(w, "error", 503)
		default:
			w.WriteHeader(204)
		}
	}))
	defer h.Close()
	g, e := New(h.URL, token)
	if e != nil {
		t.Fatal(e)
	}
	g.client.Transport = h.Client().Transport
	for i := range 3 {
		if (g.Send(t.Context(), "test", map[string]string{"message": "fixture"}) == nil) != (i == 2) {
			t.Fatal(i)
		}
	}
}

func TestReplyContract(t *testing.T) {
	h := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Idempotency-Key") == "" || r.Header.Get("Authorization") != "Bearer "+strings.Repeat("a", 32) {
			t.Error("auth")
		}
		w.Write([]byte(`{"text":"sample"}`))
	}))
	defer h.Close()
	g, e := New(h.URL, strings.Repeat("a", 32))
	if e != nil {
		t.Fatal(e)
	}
	g.client.Transport = h.Client().Transport
	if out, e := g.Compose(t.Context(), "title", "guide"); e != nil || out != "sample" {
		t.Fatal(e)
	}
}
