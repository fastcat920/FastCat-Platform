package terminal

import (
	"crypto/ed25519"
	"encoding/json"
	"fastcat.local/platform/sdk/remote"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestHostsDiscovery(t *testing.T) {
	pub, key, _ := ed25519.GenerateKey(nil)
	var raw []byte
	a := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(503) }))
	defer a.Close()
	b := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/oss/fastcat-v2.json":
			w.Write(raw)
		case "/v1/public/features":
			w.Write([]byte(`{"signup":true,"client_features":{"revision":3,"support":true,"store":true,"invite":true,"latency":"icon","links":{"site":"https://site.example.org"}}}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer b.Close()
	boot := remote.Bootstrap{Deployment: "discovery-lab", PublicKey: pub, Minimum: 1, URLs: []string{a.URL + "/cfg", b.URL + "/oss/fastcat-v2.json"}}
	raw, _ = remote.SignDiscovery(boot.Deployment, 3, time.Now(), []string{a.URL, b.URL}, key)
	for _, host := range []string{"android", "ios", "tvos", "macos", "windows", "linux"} {
		opts, _ := json.Marshal(config{Name: host, Root: b.Certificate().Raw, OSS: &boot, Target: remote.Host(host, "1.2.3", 1)})
		m, err := New(string(opts), testKey("feature-test"), "")
		if err != nil {
			t.Fatal(host, err)
		}
		status := m.Invoke("status", "")
		if m.SavedRemote() != string(raw) || !strings.Contains(status, `"support":true`) || !strings.Contains(status, "site.example.org") {
			t.Fatal(host, "fallback failed")
		}
		m.Close()
	}
}
