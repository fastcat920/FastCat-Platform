package terminal

import (
	"context"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

type resolverTestTransport struct{ code int }

func (r resolverTestTransport) RoundTrip(q *http.Request) (*http.Response, error) {
	content, e := io.ReadAll(q.Body)
	q.Body.Close()
	if e != nil || q.Method != "POST" || q.Header.Get("Content-Type") != "application/dns-message" || len(content) != 12 {
		return nil, invalid
	}
	return &http.Response{StatusCode: r.code, Header: http.Header{"Content-Type": {"application/dns-message"}}, Body: io.NopCloser(strings.NewReader("1234567890123"))}, nil
}
func TestToolDoH(t *testing.T) {
	for _, raw := range []string{"1.1.1.1", "8.8.8.8:5353", "tls://dns.example.com:853", "https://dns.example.com/dns-query", "https://[2606:4700:4700::1111]/dns-query"} {
		if _, e := parseResolver(raw, false); e != nil {
			t.Errorf("unexpected rejection %s", raw)
		}
	}
	for _, raw := range []string{"", "http://example.org", "tls://host/path", "tls://192.168.1.1", "https://user:pwd@example.org/", "https://example.org:0", "https://example.org/?token=1", "localhost"} {
		if _, e := parseResolver(raw, false); e == nil {
			t.Errorf("invalid accepted %s", raw)
		}
	}
	for _, code := range []int{200, 302} {
		a, b := net.Pipe()
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		go serveDNSHTTPS(ctx, b, resolverTestTransport{code}, "https://dns.example.com/dns-query")
		if _, e := a.Write([]byte("\x00\x0c123456789012")); e != nil {
			t.Fatal(e)
		}
		body, e := io.ReadAll(a)
		a.Close()
		cancel()
		if e != nil || code == 200 && string(body) != "\x00\x0d1234567890123" || code == 302 && len(body) != 0 {
			t.Fatalf("DoH reply %d %q %v", code, body, e)
		}
	}
}
