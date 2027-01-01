package terminal

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/experience"
	"fastcat.local/platform/sdk/remote"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

func TestRestartGuard(t *testing.T) {
	m := &Engine{}
	m.options.Target = remote.Host("windows", "2.0.0", 2)
	m.sess.Session = api.Session{Token: "sample", Device: "device", Expires: time.Now().Unix() + 60}
	m.c.Token = m.sess.Session.Token
	tx := strings.Repeat("a", 32)
	ticket := restartTicket{Transaction: tx, Platform: "windows", Device: "device", SessionHash: api.Hash([]byte("sample")), From: 1, To: 2, Mode: "adapter", Group: "sg", Created: time.Now().Unix()}
	for _, mutate := range []func(*restartTicket){
		func(r *restartTicket) { r.Device = "other" },
		func(r *restartTicket) { r.Created -= 901 },
		func(r *restartTicket) { r.Line = "outside" },
		func(r *restartTicket) { r.Platform = "macos" },
		func(r *restartTicket) { r.Mode = "probe" },
		func(r *restartTicket) { r.SessionHash = "other" },
		func(r *restartTicket) { r.System = true },
		func(r *restartTicket) { r.To = 3 },
		func(r *restartTicket) { r.Created += 30 },
	} {
		r := ticket
		mutate(&r)
		m.sess.Restart = &r
		if m.takeRestart(tx, false) || m.sess.Restart != nil {
			t.Fatal("accepted invalid restart")
		}
	}
	m.sess.Restart = &ticket
	if !m.takeRestart(tx, false) || m.restoring.ticket.Group != "sg" || m.sess.Restart != nil {
		t.Fatal("valid restart rejected")
	}
	if m.takeRestart(tx, false) {
		t.Fatal("duplicate")
	}
	m.options.Target.Build = 1
	m.sess.Restart = &ticket
	if !m.takeRestart(tx, true) {
		t.Fatal("rollback")
	}
	m.cancelRestart()
	if m.restoring != nil {
		t.Fatal("not cancelled")
	}
	if !canRetryRestart(api.Error{Code: "timeout"}) || !canRetryRestart(api.Error{Code: "group_unreachable"}) {
		t.Fatal("transport errors")
	}
	for _, code := range []string{"group_empty", "expired", "no_access", "quota_exhausted", "no_authorized_line", "unauthorized", "adapter_unavailable", "invalid_trust", "update_required"} {
		if canRetryRestart(api.Error{Code: code}) {
			t.Fatal("permission retried", code)
		}
	}
}

func TestDesktopReceiptEvents(t *testing.T) {
	m := &Engine{}
	m.options.Target = remote.Host("windows", "1.0.0", 1)
	m.c.Token = "signed"
	id := strings.Repeat("b", 32)
	m.armReport(id, 2)
	m.discardInstall()
	if m.sess.Install != nil || len(m.sess.Events) > 0 {
		t.Fatal("cancel recorded as install failure")
	}
	m.armReport(id, 2)
	m.options.Target = remote.Host("windows", "2.0.0", 2)
	m.receiptReport(t.Context(), strings.Repeat("c", 32), false, false)
	if len(m.sess.Events) > 0 {
		t.Fatal("unrelated receipt")
	}
	m.receiptReport(t.Context(), id, false, false)
	m.discardInstall()
	if len(m.sess.Events) != 2 || m.sess.Events[1].Step != "installed" || m.sess.Install == nil {
		t.Fatal("activation missing")
	}
	m.sess.Events = nil
	m.receiptReport(t.Context(), id, false, false)
	if len(m.sess.Events) > 0 {
		t.Fatal("duplicate activation")
	}
	m.options.Target = remote.Host("windows", "1.0.0", 1)
	m.receiptReport(t.Context(), id, true, false)
	if len(m.sess.Events) != 2 || m.sess.Events[1].Step != "rollback" || m.sess.Install != nil {
		t.Fatal("missing late rollback")
	}
}

func TestRestartDesktopProxyPolicy(t *testing.T) {
	for _, platform := range []string{"windows", "linux", "macos"} {
		for _, previous := range []bool{false, true} {
			r := restartTicket{Platform: platform, Mode: "proxy", System: previous, Line: "pair"}
			for _, lab := range []bool{false, true} {
				args := r.connectionOptions(lab)
				if args["system"] != !lab || args["line"] != "pair" || args["mode"] != "proxy" {
					t.Fatalf("%s, legacy system=%v, lab=%v: %v", platform, previous, lab, args)
				}
			}
		}
	}
	for _, mode := range []string{"adapter", "tun"} {
		r := restartTicket{Mode: mode, Group: "sg"}
		args := r.connectionOptions(false)
		if args["system"] != false || args["group"] != "sg" || args["mode"] != mode {
			t.Fatalf("unexpected tunnel restore %v", args)
		}
	}
}

func TestDesktopResumeWithNewGrant(t *testing.T) {
	exerciseDesktopRestart(t, "proxy", func(*Engine) {})
}

func exerciseDesktopRestart(t *testing.T, mode string, checkSession func(*Engine)) {
	dsn := os.Getenv("FCP_TEST_DB")
	if dsn == "" {
		t.Skip("requires isolated database")
	}
	ctx := t.Context()
	oldKey := remote.DesktopKey
	defer func() { remote.DesktopKey = oldKey }()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	must(experience.Run(ctx, "127.0.0.1", dsn, true, func(s experience.Scene) error {
		p := s.Config
		pub, secret, e := ed25519.GenerateKey(rand.Reader)
		must(e)
		boot := remote.Bootstrap{Deployment: "install-test", PublicKey: pub, Minimum: 1, URLs: []string{p.Base + "/oss/fastcat.json"}}
		must(s.API.ConfigurePublic(boot))
		now := time.Now()
		d := remote.Document{Format: remote.Format, Deployment: boot.Deployment, Revision: 1, Issued: now.Unix(), Expires: now.Add(time.Hour).Unix(), API: p.Base, Sites: []string{p.Base}, Privacy: p.Base + "/privacy", Terms: p.Base + "/terms", Features: remote.Features{Latency: "number"}, Releases: []remote.Release{}}
		signed, e := remote.Sign(d, secret)
		must(e)
		must(s.Admin.Do(ctx, "POST", "/v1/admin/releases", api.PublishConfig{Digest: d.Digest(), Document: string(signed)}, nil))
		trust, key, e := ed25519.GenerateKey(rand.Reader)
		must(e)
		remote.DesktopKey = base64.StdEncoding.EncodeToString(trust)
		s.API.DesktopUpdateKey = remote.DesktopKey
		root := x509.NewCertPool()
		cert, e := x509.ParseCertificate(p.DER)
		must(e)
		root.AddCert(cert)
		tr := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: root}}
		defer tr.CloseIdleConnections()
		s.API.ReleaseTransport = tr
		current := remote.Host("linux", "1.0.0", 1)
		payload := []byte("signed fixture")
		a := remote.Artifact{Arch: current.Arch, Format: "appimage", URL: p.Base + "/lab/updates/FastCat.AppImage", Size: int64(len(payload)), SHA256: fmt.Sprintf("%x", sha256.Sum256(payload))}
		ver := remote.Release{Platform: current.Platform, Build: 2, Version: "1.1.0", Notes: "restart", Rollout: 10000, Artifacts: []remote.Artifact{a}, Desktop: &remote.DesktopPolicy{Mode: "normal", AutoInstall: true, ResumeVPN: true, ReminderHours: 2}}
		proof, e := (remote.DesktopProof{MinimumUpdater: 1}).Sign(key, current.Platform, remote.Update{Version: ver.Version, Build: 2, Artifact: a})
		must(e)
		s.Mux.HandleFunc("/lab/updates/FastCat.AppImage", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Write(payload)
		})
		s.Mux.HandleFunc("/lab/updates/FastCat.AppImage.fcp.json", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(proof)
		})
		must(s.Admin.Do(ctx, "POST", "/v1/admin/releases/apply", map[string]any{"previous": 0, "action": "publish", "release": ver}, nil))
		device, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		must(e)
		dir := t.TempDir()
		target := p.Target
		if mode == "adapter" {
			target = ""
		}
		open := func(tgt remote.Target, session string) *Engine {
			data, _ := json.Marshal(config{Name: "restart lab", Target: tgt, OSS: &boot, Root: p.DER, UpdateDir: dir, TestTarget: target, Cache: string(signed)})
			c, e := New(string(data), liveIdentity{device}, session)
			must(e)
			return c
		}
		m := open(current, "")
		defer m.Close()
		check := func(m *Engine, op, args, expected string) {
			t.Helper()
			r := m.Invoke(op, args)
			if !strings.Contains(r, expected) {
				t.Fatalf("op %s expected %s: %.290s", op, expected, r)
			}
		}
		credentials, _ := json.Marshal(map[string]string{"email": p.Email, "password": p.Password})
		check(m, "login", string(credentials), `"logged":true`)
		check(m, "select", `{"line":"pair"}`, `"preferred_line":"pair"`)
		check(m, "connect", `{"mode":"`+mode+`","line":"pair"}`, `"connected":true`)
		checkSession(m)
		intent := `{"revision":1,"build":2}`
		check(m, "updateStart", intent, "downloading")
		for limit := time.Now().Add(4 * time.Second); strings.Contains(m.Invoke("updateState", intent), "downloading"); {
			if time.Now().After(limit) {
				return errors.New("timeout")
			}
			time.Sleep(10 * time.Millisecond)
		}
		check(m, "updateState", intent, `"state":"ready"`)
		check(m, "updateReady", intent, `"state":"ready"`)
		if u := m.targetUpdate(m.feed.Last); u == nil || u.Installation != "verified" {
			t.Fatalf("unverified update %#v", u)
		}
		tx := strings.Repeat("c", 32)
		arm := `{"transaction":"` + tx + `","revision":1,"build":2,"restore":true,"silent":false}`
		check(m, "updateArm", strings.Replace(arm, `"silent":false`, `"silent":true`, 1), "update_busy")
		check(m, "updateArm", strings.Replace(arm, `"restore":true`, `"restore":false`, 1), `"restore":false`)
		check(m, "updateArm", arm, `"restore":true`)
		firstConnection := m.active
		saved := m.SavedSession()
		if !strings.Contains(saved, "desktop_restart") || strings.Contains(saved, p.Target) || strings.Contains(saved, p.Password) {
			t.Fatal("bad session snapshot")
		}
		check(m, "updateShutdown", "", `"connected":false`)
		m.Close()
		next := open(remote.Host("linux", "1.1.0", 2), saved)
		defer next.Close()
		if next.active != nil {
			t.Fatal("connected without receipt")
		}
		check(next, "updateResume", `{"transaction":"`+tx+`","rollback":false}`, `"pending":true`)
		if strings.Contains(next.SavedSession(), "desktop_restart") {
			t.Fatal("not consumed before attempting")
		}
		check(next, "updateReconnect", "", `"connected":true`)
		if next.line.ID != "pair" || mode == "proxy" && next.proxy == nil || next.active == nil || next.active == firstConnection {
			t.Fatal("wrong route or connection")
		}
		checkSession(next)
		check(next, "health", "", `"connected":true`)
		check(next, "updateArm", arm, `"error"`)
		check(next, "disconnect", "", `"connected":false`)
		check(next, "updateReconnect", "", `"error"`)
		group := open(remote.Host("linux", "1.1.0", 2), saved)
		defer group.Close()
		group.sess.Restart.Group = "no-longer-authorized"
		group.sess.Restart.Line = ""
		check(group, "updateResume", `{"transaction":"`+tx+`","rollback":false}`, `"pending":true`)
		check(group, "updateReconnect", "", "group_empty")
		if group.restoring != nil || group.active != nil {
			t.Fatal("group escaped or kept retrying")
		}
		rollback := open(current, saved)
		defer rollback.Close()
		check(rollback, "updateResume", `{"transaction":"`+tx+`","rollback":true}`, `"pending":true`)
		check(rollback, "updateReconnect", "", `"connected":true`)
		checkSession(rollback)
		check(rollback, "disconnect", "", `"connected":false`)
		check(rollback, "updateReconnect", "", `"error"`)
		return nil
	}))
}
