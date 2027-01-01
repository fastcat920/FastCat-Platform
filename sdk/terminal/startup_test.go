package terminal

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/remote"
)

// Local status may render from cache. The first authenticated request must not
// race a background UI task to the API in a superseded configuration.
func TestColdStartRotation(t *testing.T) {
	var oldHits, mirrorHits, currentHits atomic.Int32
	retired := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		oldHits.Add(1)
		w.WriteHeader(http.StatusUnauthorized)
		json.NewEncoder(w).Encode(api.Error{Code: "unauthorized"})
	}))
	defer retired.Close()
	var feed atomic.Value
	var offline, revoked atomic.Bool
	current := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/config":
			mirrorHits.Add(1)
			if r.Header.Get("Authorization") != "" || r.Header.Get("X-FCP-Proof") != "" {
				t.Error("credentials on config request")
			}
			if offline.Load() {
				http.Error(w, "offline", http.StatusServiceUnavailable)
				return
			}
			w.Write(feed.Load().([]byte))
		case "/v1/admin/support/heartbeat":
			json.NewEncoder(w).Encode(map[string]int64{"session_expires": time.Now().Add(30 * 24 * time.Hour).Unix()})
		case "/v1/client/overview", "/v1/admin/me":
			currentHits.Add(1)
			if r.Header.Get("Authorization") != "Bearer local-session" {
				t.Error("missing session")
			}
			if r.URL.Path == "/v1/admin/me" {
				staff := api.Staff{ID: "agent", Enabled: true, Role: "finance", Roles: []string{"finance", "support"}}
				if revoked.Load() {
					staff.Roles = staff.Roles[:1]
				}
				json.NewEncoder(w).Encode(staff)
				return
			}
			json.NewEncoder(w).Encode(api.Result{OK: true})
		default:
			http.NotFound(w, r)
		}
	}))
	defer current.Close()
	pk, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	boot := remote.Bootstrap{Deployment: "cold-start", Minimum: 1, PublicKey: pk, URLs: []string{current.URL + "/config"}}
	sign := func(rev int64, host string) []byte {
		now := time.Now()
		d := remote.Document{Format: remote.Format, Deployment: boot.Deployment, Revision: rev, Issued: now.Unix(), Expires: now.Add(time.Hour).Unix(), API: host, Sites: []string{host}, Privacy: host + "/privacy", Terms: host + "/terms", Features: remote.Features{Latency: "number"}, Releases: []remote.Release{}}
		b, e := remote.Sign(d, key)
		if e != nil {
			t.Fatal(e)
		}
		return b
	}
	before, after := sign(1, retired.URL), sign(2, current.URL)
	feed.Store(after)
	start := func(t *testing.T, name string, cache []byte) *Engine {
		t.Helper()
		host, desk := name, name == "desk"
		if desk {
			host = "ios"
		}
		cfg, _ := json.Marshal(config{Name: name, Desk: desk, Target: remote.Host(host, "0.2.0", 5), OSS: &boot, Cache: string(cache), Root: current.Certificate().Raw, TestTarget: "127.0.0.1:1"})
		device := testKey("rotation-test-key")
		s, _ := json.Marshal(saved{Desk: desk, Base: boot.Realm(), Device: api.Hash(device.PublicDER()), Session: api.Session{Token: "local-session", Expires: time.Now().Add(time.Hour).Unix()}})
		m, e := New(string(cfg), device, string(s))
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(m.Close)
		return m
	}
	t.Run("desk-renewal", func(t *testing.T) {
		m := start(t, "desk", after)
		now := time.Now().Unix()
		result := m.Invoke("deskHeartbeat", `{"view":"native","visible":true,"sequence":1}`)
		var persisted saved
		if json.Unmarshal([]byte(m.SavedSession()), &persisted) != nil || persisted.Session.Expires < now+30*86400 || persisted.Session.Token != "local-session" {
			t.Fatalf("heartbeat not persisted: %s", result)
		}
	})
	t.Run("seat-permission", func(t *testing.T) {
		m := start(t, "desk", after)
		m.Invoke("staff", "")
		if m.SavedSession() == "" {
			t.Fatal("secondary support assignment lost")
		}
		revoked.Store(true)
		defer revoked.Store(false)
		m.Invoke("staff", "")
		if m.SavedSession() != "" {
			t.Fatal("desk retained removed support job")
		}
	})
	for _, name := range []string{"android", "ios", "tvos", "macos", "windows", "linux", "desk"} {
		t.Run(name, func(t *testing.T) {
			oldHits.Store(0)
			mirrorHits.Store(0)
			currentHits.Store(0)
			m := start(t, name, before)
			original := m.SavedSession()
			if m.RemoteRevision() != 1 || original == "" || !strings.Contains(m.Invoke("status", ""), "cache") || mirrorHits.Load() != 0 {
				t.Fatal("local status waited for a network request")
			}
			first := "overview"
			if name == "desk" {
				first = "staff"
			}
			m.Invoke(first, "")
			if oldHits.Load() != 0 || currentHits.Load() != 1 || m.SavedSession() != original || m.RemoteRevision() != 2 || m.SavedRemote() != string(after) {
				t.Fatalf("first request went to old=%d new=%d; session retained=%t", oldHits.Load(), currentHits.Load(), m.SavedSession() == original)
			}
			m.Invoke("foreground", "")
			m.Invoke(first, "")
			if mirrorHits.Load() != 1 || currentHits.Load() != 2 {
				t.Fatal("duplicated startup refresh")
			}
		})
	}
	t.Run("temporary-outage", func(t *testing.T) {
		offline.Store(true)
		defer offline.Store(false)
		mirrorHits.Store(0)
		currentHits.Store(0)
		m := start(t, "android", after)
		for i := 0; i < 3; i++ {
			m.Invoke("overview", "")
			m.Invoke("foreground", "")
		}
		if currentHits.Load() != 3 || mirrorHits.Load() != 1 || m.SavedRemote() != string(after) {
			t.Fatalf("outage created %d mirror hits, %d business calls", mirrorHits.Load(), currentHits.Load())
		}
		offline.Store(false)
		if strings.Contains(m.Invoke("remote", ""), "error") || mirrorHits.Load() != 2 {
			t.Fatal("manual check suppressed during backoff")
		}
	})
}
