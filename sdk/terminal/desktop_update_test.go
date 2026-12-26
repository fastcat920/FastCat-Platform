package terminal

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fastcat.local/platform/sdk/remote"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestDesktopCheckScheduleAndTrust(t *testing.T) {
	pub, key, _ := ed25519.GenerateKey(rand.Reader)
	previous := remote.DesktopKey
	remote.DesktopKey = base64.StdEncoding.EncodeToString(pub)
	defer func() { remote.DesktopKey = previous }()
	var calls, downloads atomic.Int32
	var panel atomic.Pointer[remote.Catalog]
	payload := []byte("test-only")
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/public/features":
			calls.Add(1)
			json.NewEncoder(w).Encode(map[string]any{"signup": false, "client_releases": panel.Load()})
		case "/oss":
			w.WriteHeader(503) // bootstrap refresh unavailable, valid cache is independent
		case "/FastCat.AppImage":
			downloads.Add(1)
			w.Write(payload)
		default:
			t.Error(r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	root, secret, _ := ed25519.GenerateKey(rand.Reader)
	boot := remote.Bootstrap{Deployment: "desktop", PublicKey: root, Minimum: 1, URLs: []string{srv.URL + "/oss"}}
	now := time.Now()
	cache, err := remote.Sign(remote.Document{Deployment: boot.Deployment, Format: remote.Format, Revision: 3, Issued: now.Unix(), Expires: now.Unix() + 3600, API: srv.URL, Sites: []string{srv.URL}, Privacy: srv.URL + "/privacy", Terms: srv.URL + "/terms", Features: remote.Features{Latency: "number"}, Releases: []remote.Release{}}, secret)
	if err != nil {
		t.Fatal(err)
	}
	target := remote.Host("linux", "1.0.0", 10)
	a := remote.Artifact{Arch: target.Arch, Format: "appimage", Size: int64(len(payload)), SHA256: fmt.Sprintf("%x", sha256.Sum256(payload)), URL: srv.URL + "/FastCat.AppImage"}
	u := remote.Update{Version: "2.0.0", Build: 12, Artifact: a}
	proof, err := (remote.DesktopProof{MinimumUpdater: 1}).Sign(key, "linux", u)
	if err != nil {
		t.Fatal(err)
	}
	publish := func(rev int64, p remote.DesktopProof) {
		panel.Store(&remote.Catalog{Revision: rev, Managed: []string{"linux"}, Releases: []remote.Release{{Platform: "linux", Version: u.Version, Build: u.Build, Rollout: 10000, Desktop: &remote.DesktopPolicy{Mode: "recommended", AutoInstall: true, ReminderHours: 2}, Artifacts: []remote.Artifact{a}, Proofs: map[string]remote.DesktopProof{target.Arch: p}}}})
	}
	publish(1, proof)
	settings, _ := json.Marshal(config{OSS: &boot, Cache: string(cache), Name: "linux", Target: target, Root: srv.Certificate().Raw, UpdateDir: t.TempDir()})
	open := func() *Engine {
		m, e := New(string(settings), testKey("desktop-test"), "")
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(m.Close)
		return m
	}
	m := open()
	if r := m.Invoke("status", ""); !strings.Contains(r, `"installation":"verified"`) {
		t.Fatal(r)
	}
	m.panelChecked = now.Add(-6 * time.Minute)
	m.Invoke("updatePulse", "")
	if calls.Load() != 1 {
		t.Fatal("scheduled too soon")
	}
	m.Invoke("foreground", "")
	if calls.Load() != 2 {
		t.Fatal("foreground")
	}
	m.panelChecked = now.Add(-31 * time.Minute)
	m.Invoke("updatePulse", "")
	if calls.Load() != 3 {
		t.Fatal("pulse")
	}
	m.Invoke("remote", "")
	if calls.Load() != 4 {
		t.Fatal("manual check")
	}
	if r := m.Invoke("updateIgnore", `{"build":12}`); !strings.Contains(r, "error") {
		t.Fatal(r)
	}
	if r := m.Invoke("updateLater", `{"build":12}`); !strings.Contains(r, `"remind":false`) || m.sess.MutedUntil-now.Unix() < 7200 || m.sess.MutedUntil-now.Unix() > 7205 {
		t.Fatal(r)
	}
	if r := open().Invoke("status", ""); !strings.Contains(r, `"remind":false`) {
		t.Fatal(r)
	}
	broken := proof
	broken.Signature = base64.StdEncoding.EncodeToString(make([]byte, 64))
	publish(2, broken)
	if r := m.Invoke("updateStart", `{"build":12,"revision":2}`); !strings.Contains(r, "update_untrusted") || downloads.Load() != 0 {
		t.Fatal(r)
	}
	publish(3, proof)
	if r := m.Invoke("updateStart", `{"build":12,"revision":3}`); !strings.Contains(r, "downloading") {
		t.Fatal(r)
	}
	panel.Store(&remote.Catalog{Revision: 4, Managed: []string{"linux"}, Releases: []remote.Release{}})
	if r := m.Invoke("updateReady", `{"build":12,"revision":3}`); !strings.Contains(r, "update_changed") || m.transfer != nil {
		t.Fatal(r)
	}
}
