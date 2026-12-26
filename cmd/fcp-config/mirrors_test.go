package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"fastcat.local/platform/sdk/remote"
)

func TestMirrorAgreement(t *testing.T) {
	pub, key, e := ed25519.GenerateKey(rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	now := time.Now().Unix()
	signed := func(rev int64, mode string) []byte {
		d := remote.Document{Format: remote.Format, Deployment: "sample", Issued: now - 1, Expires: now + 3600, Revision: rev, API: "https://api.example.invalid", Sites: []string{"https://web.example.invalid"}, Terms: "https://web.example.invalid/terms", Privacy: "https://web.example.invalid/privacy", Features: remote.Features{Latency: mode}, Releases: []remote.Release{}}
		raw, e := remote.Sign(d, key)
		if e != nil {
			t.Fatal(e)
		}
		return raw
	}
	want := signed(5, "number")
	files := map[string][]byte{"/ok": want, "/old": signed(4, "number"), "/next": signed(6, "number"), "/different": signed(5, "icon"), "/format": append(bytes.Clone(want), '\n'), "/wrong": bytes.Replace(want, []byte("number"), []byte("icon"), 1)}
	var calls atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != "GET" || r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" || r.URL.RawQuery != "" || r.Header.Get("Cache-Control") != "no-cache" {
			t.Error("unexpected request")
		}
		if raw, ok := files[r.URL.Path]; ok {
			w.Write(raw)
			return
		}
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "/must-not-fetch", 302)
			return
		}
		t.Error("redirect followed")
	}))
	defer srv.Close()
	var out bytes.Buffer
	b := remote.Bootstrap{Deployment: "sample", URLs: []string{srv.URL + "/ok"}, PublicKey: pub, Minimum: 1}
	run := func(raw []byte) error {
		out.Reset()
		return checkMirrors(t.Context(), b, raw, srv.Client().Transport, &out)
	}
	if run(files["/wrong"]) == nil || calls.Load() != 0 {
		t.Fatal("network contacted before local verification")
	}
	if e = run(want); e != nil || !strings.Contains(out.String(), "mirror=1 state=ok") {
		t.Fatal(e)
	}
	for _, tc := range []struct{ path, state string }{{"old", "stale"}, {"next", "ahead"}, {"different", "conflict"}, {"format", "different_bytes"}, {"wrong", "invalid"}, {"redirect", "unavailable"}} {
		b.URLs = []string{srv.URL + "/ok", srv.URL + "/" + tc.path}
		if run(want) == nil || !strings.Contains(out.String(), "mirror=2 state="+tc.state+" ") || strings.Contains(out.String(), srv.URL) {
			t.Fatalf("%s %s", tc.path, out.String())
		}
	}
}
