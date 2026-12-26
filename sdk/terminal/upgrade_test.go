package terminal

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"fastcat.local/platform/internal/staging"
	"fastcat.local/platform/sdk/remote"
)

func TestSignedUpgrade(t *testing.T) {
	var panel atomic.Pointer[remote.Catalog]
	var current atomic.Value
	var fetch atomic.Int32
	var blocked atomic.Bool
	payload := []byte("isolated build")
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/public/features":
			json.NewEncoder(w).Encode(map[string]any{"signup": false, "client_releases": panel.Load()})
		case "/oss":
			if blocked.Load() {
				w.WriteHeader(503)
				return
			}
			w.Write(current.Load().([]byte))
		case "/apk":
			fetch.Add(1)
			w.Write(payload)
		default:
			t.Error("unexpected endpoint", r.URL.Path)
			w.WriteHeader(400)
		}
	}))
	defer srv.Close()
	pub, key, _ := ed25519.GenerateKey(rand.Reader)
	b := remote.Bootstrap{Deployment: "lab", PublicKey: pub, Minimum: 1, URLs: []string{srv.URL + "/oss"}}
	now := time.Now()
	u := remote.Artifact{Arch: "universal", Format: "apk", Size: int64(len(payload)), SHA256: fmt.Sprintf("%x", sha256.Sum256(payload)), URL: srv.URL + "/apk"}
	doc := remote.Document{Deployment: b.Deployment, Format: remote.Format, Revision: 1, Issued: now.Unix(), Expires: now.Unix() + 600, API: srv.URL, Sites: []string{srv.URL}, Terms: srv.URL + "/terms", Privacy: srv.URL + "/priv", Features: remote.Features{Latency: "number"}, Releases: []remote.Release{
		{Platform: "android", Build: 38, Version: "1.0.1", RequiredBelow: 30, Rollout: 10000, Artifacts: []remote.Artifact{u}},
		{Platform: "macos-store", Build: 90, Version: "1.1.0", Rollout: 10000, Artifacts: []remote.Artifact{{Format: "appstore", Arch: "universal", URL: "https://apps.apple.com/app/id1234"}}},
	}}
	publish := func() {
		signed, e := remote.Sign(doc, key)
		if e != nil {
			t.Fatal(e)
		}
		current.Store(signed)
	}
	publish()
	dir := t.TempDir()
	settings, _ := json.Marshal(config{OSS: &b, Name: "android", Target: remote.Host("android", "1.0.0", 22), Root: srv.Certificate().Raw, UpdateDir: dir})
	core, err := New(string(settings), testKey("android"), "")
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	if r := core.Invoke("foreground", ""); !strings.Contains(r, `"required":true`) {
		t.Fatal(r)
	}
	if r := core.Invoke("overview", ""); !strings.Contains(r, "update_required") {
		t.Fatal(r)
	}
	intent := `{"revision":1,"build":38}`
	for _, bad := range []string{`{"build":38}`, `{"revision":1,"build":39}`, `{"revision":1,"build":38,"url":"https://other.invalid/"}`} {
		if !strings.Contains(core.Invoke("updateStart", bad), "error") {
			t.Error("intent accepted", bad)
		}
	}
	run := func(core *Engine, intent string) string {
		t.Helper()
		if r := core.Invoke("updateStart", intent); strings.Contains(r, "error") {
			t.Fatal(r)
		}
		limit := time.Now().Add(3 * time.Second)
		for {
			r := core.Invoke("updateState", intent)
			var p staging.Progress
			if json.Unmarshal([]byte(r), &p) != nil || p.Path != "" || time.Now().After(limit) {
				t.Fatal(r)
			}
			if p.State == "ready" {
				break
			}
			if p.State != "downloading" {
				t.Fatal(r)
			}
			time.Sleep(time.Millisecond * 10)
		}
		var v staging.Progress
		r := core.Invoke("updateReady", intent)
		if json.Unmarshal([]byte(r), &v) != nil || v.Path == "" || v.Received != u.Size {
			t.Fatal(r)
		}
		return v.Path
	}
	// A panel-only update works with an unreachable config mirror and the same signed config revision.
	panel.Store(&remote.Catalog{Revision: 10, Managed: []string{"android"}, Releases: []remote.Release{{Platform: "android", Version: "2.0.0", Build: 42, Rollout: 10000, Notes: "From panel", Artifacts: []remote.Artifact{u}}}})
	second, err := New(string(settings), testKey("android"), "")
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	blocked.Store(true)
	if r := second.Invoke("remote", ""); !strings.Contains(r, "From panel") || !strings.Contains(r, `"update_revision":10`) {
		t.Fatal(r)
	}
	if r := second.Invoke("updateIgnore", `{"build":42}`); !strings.Contains(r, `"remind":false`) {
		t.Fatal(r)
	}
	panelIntent := `{"revision":10,"build":42}`
	run(second, panelIntent)
	panel.Store(&remote.Catalog{Revision: 11, Managed: []string{"android"}, Releases: []remote.Release{}})
	if r := second.Invoke("updateReady", panelIntent); !strings.Contains(r, "update_changed") {
		t.Fatal(r)
	}
	if r := second.Invoke("remote", ""); !strings.Contains(r, `"update":null`) {
		t.Fatal(r)
	}
	panel.Store(nil)
	blocked.Store(false)
	fetch.Store(0)
	path := run(core, intent)
	if e := os.WriteFile(path, []byte("bad"), 0600); e != nil {
		t.Fatal(e)
	}
	if r := core.Invoke("updateReady", intent); !strings.Contains(r, "update_changed") {
		t.Fatal("tampered", r)
	}
	if path != run(core, intent) || fetch.Load() != 2 {
		t.Fatal("unexpected count")
	}
	core.options.Target = remote.Host("macos", "0.0.9", 22)
	if core.targetUpdate(doc) != nil {
		t.Fatal("dmg distribution received store package")
	}
	core.options.SystemTunnel = true
	if v := core.targetUpdate(doc); v == nil || v.Artifact.Format != "appstore" {
		t.Fatal("store not selected")
	}
	core.options.SystemTunnel = false
	core.options.Target = remote.Host("android", "1.0.0", 22)
	blocked.Store(true)
	if r := core.Invoke("updateReady", intent); !strings.Contains(r, "path") {
		t.Fatal("unavailable mirror must retain fresh signed policy", r)
	}
	blocked.Store(false)
	for _, bad := range [][]byte{[]byte("{}"), make([]byte, remote.MaxSize+1)} {
		current.Store(bad)
		if r := core.Invoke("updateReady", intent); !strings.Contains(r, "config_invalid") || strings.Contains(r, "path") {
			t.Fatal("invalid mirror", r)
		}
	}
	doc.Revision = 2
	doc.Releases = []remote.Release{}
	publish()
	// No manual or scheduled refresh between server withdrawal and confirmation.
	if r := core.Invoke("updateReady", intent); !strings.Contains(r, "update_changed") || core.transfer != nil {
		t.Fatal("revocation", r)
	}
}
