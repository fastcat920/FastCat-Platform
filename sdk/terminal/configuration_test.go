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

type testKey string

func (k testKey) PublicDER() []byte           { return []byte(k) }
func (k testKey) SignMessage(b []byte) []byte { return []byte("lab-only") }

func TestOneDocumentAllHosts(t *testing.T) {
	var current atomic.Value
	var online atomic.Bool
	online.Store(true)
	var accesses, logins atomic.Int32
	var enabled, override, rejectLogout atomic.Bool
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/public/features":
			if r.Header.Get("Authorization") != "" || r.Header.Get("X-FCP-Proof") != "" {
				t.Error("unexpected identity")
			}
			if override.Load() {
				json.NewEncoder(w).Encode(map[string]any{"signup": enabled.Load(), "client_features": panelFeatures{Revision: 2, Support: true, Latency: "icon"}})
				return
			}
			json.NewEncoder(w).Encode(map[string]bool{"signup": enabled.Load(), "verify_email": true})
		case "/config":
			if r.Header.Get("Authorization") != "" || r.Header.Get("X-FCP-Proof") != "" || r.Header.Get("Cookie") != "" || r.URL.RawQuery != "" {
				t.Error("identity sent to mirror")
			}
			if !online.Load() {
				http.Error(w, "offline", 503)
				return
			}
			accesses.Add(1)
			w.Write(current.Load().([]byte))
		case "/v1/auth/login":
			json.NewEncoder(w).Encode(api.Session{Token: "only-local-session", Device: "device", Expires: time.Now().Add(time.Hour).Unix() + int64(logins.Add(1))})
		case "/v1/devices/presence":
			if r.Method != "POST" || r.Header.Get("X-FCP-Proof") == "" {
				t.Error("device proof missing")
			}
			json.NewEncoder(w).Encode(api.Result{OK: true})
		case "/v1/auth/logout":
			if rejectLogout.Load() {
				http.Error(w, "offline", 503)
				return
			}
			json.NewEncoder(w).Encode(api.Result{OK: true})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	pub, key, e := ed25519.GenerateKey(rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("AppData", t.TempDir())
	now := time.Now()
	b := remote.Bootstrap{Deployment: "native-lab", URLs: []string{srv.URL + "/config"}, PublicKey: pub, Minimum: 1}
	doc := remote.Document{Format: remote.Format, Deployment: b.Deployment, Revision: 3, Issued: now.Unix(), Expires: now.Add(time.Hour).Unix(), API: srv.URL, Sites: []string{srv.URL}, Terms: srv.URL + "/terms", Privacy: srv.URL + "/privacy", Features: remote.Features{Support: true, Latency: "icon"}, Releases: []remote.Release{}}
	publish := func() {
		raw, e := remote.Sign(doc, key)
		if e != nil {
			t.Fatal(e)
		}
		current.Store(raw)
	}
	publish()
	hosts := []string{"ios", "tvos", "macos", "android", "windows", "linux"}
	run := func(host, cache, session string, expect bool) *Engine {
		raw, _ := json.Marshal(config{Name: host, Base: "https://deliberately-wrong.invalid", Root: srv.Certificate().Raw, OSS: &b, Target: remote.Host(host, "1.2.3", 10), Cache: cache})
		m, e := New(string(raw), testKey("native-test-identity"), session)
		if expect != (e == nil) {
			t.Fatalf("unexpected result %s %v", host, e)
		}
		return m
	}
	var engines []*Engine
	for _, name := range hosts {
		m := run(name, "", "", true)
		defer m.Close()
		engines = append(engines, m)
		if m.SavedRemote() != string(current.Load().([]byte)) || m.c.Base != srv.URL || m.feed.Last.Digest() != doc.Digest() {
			t.Fatal(name)
		}
		if !strings.Contains(m.Invoke("register", "{}"), "disabled") {
			t.Fatal("registration gate")
		}
		login := m.Invoke("login", `{"email":"demo@example.invalid","password":"lab-secret"}`)
		if !strings.Contains(login, `"logged":true`) || strings.Contains(login, "only-local-session") || strings.Contains(m.SavedRemote(), "only-local-session") {
			t.Fatal(name, "credentials")
		}
		for _, active := range []bool{true, false} {
			body, _ := json.Marshal(map[string]any{"scope": memberScope(m.c.Token), "at_ms": time.Now().UnixMilli(), "foreground": active})
			if got := m.Invoke("devicePresence", string(body)); got != "true" {
				t.Fatal(name, "presence", got)
			}
		}
	}
	if accesses.Load() != int32(len(hosts)) {
		t.Fatal("initial fetch count")
	}
	enabled.Store(true)
	test := run("android", "", "", true)
	defer test.Close()
	if !strings.Contains(test.Invoke("status", ""), `"registration":true`) || !strings.Contains(test.Invoke("status", ""), `"verify_email":true`) {
		t.Fatal("registration override")
	}
	enabled.Store(false)
	if !strings.Contains(test.Invoke("foreground", ""), `"registration":false`) {
		t.Fatal("registration refresh")
	}
	cache, session := engines[0].SavedRemote(), engines[0].SavedSession()
	online.Store(false)
	restored := run("ios", cache, session, true)
	defer restored.Close()
	if !strings.Contains(restored.Invoke("status", ""), `"source":"cache"`) || restored.SavedSession() != session {
		t.Fatal("offline launch")
	}
	if !strings.Contains(restored.Invoke("remote", ""), "config_unavailable") || restored.SavedRemote() != cache {
		t.Fatal("graceful offline")
	}
	run("linux", strings.Replace(cache, "icon", "number", 1), session, false)
	online.Store(true)
	doc.Revision++
	doc.Features.Latency = "number"
	doc.Features.Support = false
	publish()
	for i, m := range append(engines, restored) {
		// Login timestamps and token lifetimes are per session. The public
		// envelope must agree across platforms, the session only with itself.
		before := m.SavedSession()
		if before == "" {
			t.Errorf("host %d missing session before public refresh", i)
		}
		op := "remote"
		if m == restored {
			op = "foreground"
		}
		if !strings.Contains(m.Invoke(op, ""), `"latency":"number"`) || !strings.Contains(m.Invoke("supportOpen", ""), "disabled") {
			t.Fatal("active change")
		}
		if m.SavedRemote() != string(current.Load().([]byte)) {
			t.Errorf("host %d stale document", i)
		}
		if m.SavedSession() != before {
			t.Errorf("host %d session changed during refresh", i)
		}
	}
	override.Store(true)
	for i, m := range engines {
		before := m.SavedRemote()
		v := m.Invoke("foreground", "")
		if !strings.Contains(v, `"support":true`) || !strings.Contains(v, `"hide_store":true`) || !strings.Contains(v, `"hide_invite":true`) || !strings.Contains(v, `"latency":"icon"`) || before != m.SavedRemote() {
			t.Fatal(hosts[i], "panel settings")
		}
	}
	override.Store(false)
	hits := accesses.Load()
	restored.Invoke("foreground", "")
	if hits != accesses.Load() {
		t.Fatal("unnecessary foreground request")
	}
	old := restored.SavedRemote()
	current.Store([]byte(cache))
	if !strings.Contains(restored.Invoke("remote", ""), "config_rollback") || restored.SavedRemote() != old {
		t.Fatal("rollback after login")
	}
	rejectLogout.Store(true)
	if !strings.Contains(restored.Invoke("logout", ""), `"logout_unconfirmed":true`) {
		t.Fatal("offline logout concealed pending server slot")
	}
	rejectLogout.Store(false)
	if restored.SavedSession() != "" || restored.SavedRemote() != old {
		t.Fatal("logout wiped configuration")
	}
	doc.Deployment = "second-lab"
	b.Deployment = doc.Deployment
	publish()
	different := run("ios", cache, session, true)
	defer different.Close()
	if different.SavedSession() != "" {
		t.Error("session crossed deployments")
	}
}

func TestTunnelSharesVerifiedCache(t *testing.T) {
	pub, key, e := ed25519.GenerateKey(rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	now := time.Now()
	oldAPI, newAPI := "https://old.example.invalid", "https://new.example.invalid"
	var requests atomic.Int32
	var served atomic.Value
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Write(served.Load().([]byte))
	}))
	defer srv.Close()
	boot := remote.Bootstrap{Deployment: "peer-test", PublicKey: pub, Minimum: 1, URLs: []string{srv.URL + "/fastcat.json"}}
	sign := func(rev int64, api string, issued time.Time) string {
		d := remote.Document{Format: remote.Format, Deployment: boot.Deployment, Revision: rev, Issued: issued.Unix(), Expires: issued.Add(time.Hour).Unix(), API: api, Sites: []string{api}, Terms: api + "/terms", Privacy: api + "/privacy", Features: remote.Features{Latency: "number"}, Releases: []remote.Release{}}
		raw, err := remote.Sign(d, key)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	v1, v2 := sign(1, oldAPI, now), sign(2, newAPI, now)
	expired := sign(3, newAPI, now.Add(-2*time.Hour))
	v4 := sign(4, newAPI, now)
	served.Store([]byte(v1))
	for _, host := range []string{"ios", "tvos"} {
		t.Run(host, func(t *testing.T) {
			requests.Store(0)
			start := func(local, peer string) *Engine {
				raw, _ := json.Marshal(config{Name: host, Target: remote.Host(host, "1.0.0", 1), Cache: local, PeerCache: peer, OSS: &boot, Root: srv.Certificate().Raw})
				c, err := New(string(raw), testKey("shared-test"), "")
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(c.Close)
				return c
			}
			app := start(v1, "")
			tunnel := start(v1, v2)
			if tunnel.SavedRemote() != v2 || tunnel.c.Base != newAPI || start(v2, v1).SavedRemote() != v2 || requests.Load() != 0 {
				t.Fatal("cold start did not select the highest verified cache locally")
			}
			app.ObserveRemote(tunnel.SavedRemote())
			for _, other := range []string{v1, sign(2, oldAPI, now), strings.Replace(v4, "new.", "old.", 1), "{}", strings.Repeat("a", remote.MaxSize+1)} {
				app.ObserveRemote(other)
				if app.SavedRemote() != v2 || app.c.Base != newAPI || app.SavedSession() != "" {
					t.Fatal("stale, conflicting or untrusted peer accepted")
				}
			}
			app.ObserveRemote(expired)
			if !strings.Contains(app.Invoke("foreground", ""), "config_rollback") || app.SavedRemote() != expired {
				t.Fatal("fell back past authenticated expiry")
			}
			app.ObserveRemote(v4)
			if !strings.Contains(app.Invoke("foreground", ""), `"revision":4`) {
				t.Fatal("failed to recover from signed peer")
			}
		})
	}
}
