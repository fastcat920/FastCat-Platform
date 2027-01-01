//go:build web

package webui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGuideSandbox(t *testing.T) {
	mux := http.NewServeMux()
	Register(mux)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "https://example.org/assets/guide-reader.html", nil))
	policy := w.Header().Get("Content-Security-Policy")
	if w.Code != 200 || !strings.Contains(policy, "sandbox allow-scripts") || strings.Contains(policy, "allow-same-origin") || !strings.Contains(policy, "frame-ancestors 'self'") {
		t.Fatal(w.Code, policy)
	}
}
func TestPreviewStyle(t *testing.T) {
	const local = "127.0.0.1:18080"
	mux := http.NewServeMux()
	Register(mux)
	defer func() { previewHost = "" }()
	for _, tc := range []struct {
		build, host string
		allow       bool
	}{{"", local, false}, {local, "example.org", false}, {local, local, true}} {
		previewHost = tc.build
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", "http://"+tc.host+"/", nil))
		policy := w.Header().Get("Content-Security-Policy")
		if w.Code != 200 || strings.Contains(policy, "style-src 'self' 'unsafe-inline'") != tc.allow || !strings.Contains(policy, "script-src 'self';") || !strings.Contains(policy, "frame-ancestors 'none';") {
			t.Fatal(tc, policy)
		}
	}
}
