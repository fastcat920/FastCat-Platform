package control_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/network/protocol"
	"fastcat.local/platform/sdk/client"
	"fastcat.local/platform/sdk/remote"
	"fastcat.local/platform/sdk/terminal"
	"golang.org/x/crypto/bcrypt"
	"sync/atomic"
)

type upgradeDevice struct{ protocol.Signer }

func (d upgradeDevice) PublicDER() []byte           { p, _ := d.PublicKey(); return p }
func (d upgradeDevice) SignMessage(b []byte) []byte { p, _ := d.Sign(b); return p }

func TestFCBoardUpgradeRecovery(t *testing.T) {
	ctx := t.Context()
	f := migrationFixture(t)
	x := dgSnapshot(t, f)
	_, e := f.svc.ImportFCBoard(ctx, &x, true)
	must(t, e)
	fresh := f.device(t)
	c := fresh
	first, e := c.ExchangeFCBoard(ctx, "Bearer "+testDG, "new")
	must(t, e)
	if c.Token != first.Token || c.Token == "" || first.Expires != x.Captured+900 {
		t.Fatal("receipt")
	}
	// Simulate the response being lost before the native vault commits it.
	clone := fresh
	retry, e := clone.ExchangeFCBoard(ctx, testDG, "new")
	must(t, e)
	if first != retry {
		t.Fatal("recovery changed the session or extended expiry")
	}
	other := f.device(t)
	if _, e = other.ExchangeFCBoard(ctx, testDG, "new"); e == nil || other.Token != "" {
		t.Fatal("different key got receipt")
	}
	if _, e = c.ExchangeFCBoard(ctx, testDG, "new"); e == nil || c.Token != first.Token {
		t.Fatal("overwrote active login")
	}
	countFC(t, f, "SELECT count(*) FROM active_devices", 1)
	countFC(t, f, "SELECT count(*) FROM sessions WHERE NOT revoked AND digest=$1", 1, api.Hash([]byte(c.Token)))
	_, e = f.db.Exec(ctx, "UPDATE sessions SET revoked=true WHERE digest=$1", api.Hash([]byte(c.Token)))
	must(t, e)
	if _, e = fresh.ExchangeFCBoard(ctx, testDG, "new"); e == nil {
		t.Fatal("restored revoked session")
	}
}

func TestFCBoardShortPasswordLogin(t *testing.T) {
	f := migrationFixture(t)
	x := snapshot(t)
	secret := "old-demo"
	hash, err := bcrypt.GenerateFromPassword([]byte(secret), bcrypt.MinCost)
	must(t, err)
	x.Users[0].Hash = strings.Replace(string(hash), "$2a$", "$2y$", 1)
	_, err = f.svc.ImportFCBoard(t.Context(), &x, true)
	must(t, err)
	c := f.device(t)
	_, err = c.Login(t.Context(), x.Users[0].Email, secret, "old")
	must(t, err)
	countFC(t, f, "SELECT count(*) FROM accounts WHERE lower(email)=lower($1) AND NOT rekey", 1, x.Users[0].Email)
}

func TestFCBoardUpgradeSixPlatforms(t *testing.T) {
	for _, platform := range []string{"android", "ios", "tvos", "macos", "linux", "windows"} {
		t.Run(platform, func(t *testing.T) {
			f := migrationFixture(t)
			x := dgSnapshot(t, f)
			_, e := f.svc.ImportFCBoard(t.Context(), &x, true)
			must(t, e)
			pk, signing, e := ed25519.GenerateKey(rand.Reader)
			must(t, e)
			var doc []byte
			mux := http.NewServeMux()
			mux.HandleFunc("GET /config", func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "" || r.Header.Get("X-FCP-Proof") != "" {
					t.Error("credential on config request")
				}
				w.Write(doc)
			})
			f.svc.Register(mux)
			srv := httptest.NewTLSServer(mux)
			defer srv.Close()
			boot := remote.Bootstrap{Deployment: "upgrade-lab", Minimum: 1, PublicKey: pk, URLs: []string{srv.URL + "/config"}}
			now := time.Now()
			doc, e = remote.Sign(remote.Document{Format: remote.Format, Deployment: boot.Deployment, Revision: 1, Issued: now.Unix(), Expires: now.Add(time.Hour).Unix(), API: srv.URL, Sites: []string{srv.URL}, Privacy: srv.URL + "/privacy", Terms: srv.URL + "/terms", Features: remote.Features{Latency: "number"}, Releases: []remote.Release{}}, signing)
			must(t, e)
			cfg, e := json.Marshal(map[string]any{"name": "demo", "target": remote.Host(platform, "4.0.0", 4), "oss": boot, "remote_cache": string(doc), "root": srv.Certificate().Raw, "system_tunnel": true})
			must(t, e)
			k := upgradeDevice{f.device(t).Key}
			m, e := terminal.New(string(cfg), k, "")
			must(t, e)
			defer m.Close()
			if !strings.Contains(m.Invoke("status", ""), `"legacy_login":true`) {
				t.Fatal("upgrade unavailable")
			}
			body, _ := json.Marshal(map[string]string{"credential": testDGSub})
			if !strings.Contains(m.Invoke("legacyLogin", string(body)), `"error"`) || m.SavedSession() != "" {
				t.Fatal("accepted subscription")
			}
			body, _ = json.Marshal(map[string]string{"credential": "Bearer " + testDG})
			reply := m.Invoke("legacyLogin", string(body))
			if !strings.Contains(reply, `"logged":true`) || strings.Contains(reply, testDG) || strings.Contains(reply, `"token"`) || strings.Contains(reply, `"legacy_login":true`) {
				t.Fatal("upgrade response")
			}
			saved := m.SavedSession()
			if saved == "" || strings.Contains(saved, testDG) {
				t.Fatal("wrong persisted state")
			}
			if !strings.Contains(m.Invoke("legacyLogin", string(body)), `"error"`) || m.SavedSession() != saved {
				t.Fatal("active login overwritten")
			}
			restored, e := terminal.New(string(cfg), k, saved)
			must(t, e)
			defer restored.Close()
			if !strings.Contains(restored.Invoke("status", ""), `"logged":true`) || strings.Contains(restored.Invoke("overview", ""), `"error":`) {
				t.Fatal("restored account")
			}
			wrong, e := terminal.New(string(cfg), upgradeDevice{f.device(t).Key}, saved)
			must(t, e)
			defer wrong.Close()
			if wrong.SavedSession() != "" {
				t.Fatal("session restored on another device")
			}
			countFC(t, f, "SELECT count(*) FROM active_devices", 1)
		})
	}
}

func TestFCBoardExchangeThenChangePassword(t *testing.T) {
	ctx := t.Context()
	f := migrationFixture(t)
	x, old := fcLoginSnapshot(t)
	x.Users[0].Algo = "sha256"
	x.Users[0].Hash = api.Hash([]byte("old-demo"))
	_, e := f.svc.ImportFCBoard(ctx, &x, true)
	must(t, e)
	member := f.device(t)
	_, e = member.ExchangeFCBoard(ctx, old, "new")
	must(t, e)
	change := func(p string) error {
		return member.Do(ctx, "POST", "/v1/auth/password", api.PasswordChange{Old: p, New: pass}, nil)
	}
	if change("nope") == nil {
		t.Fatal("accepted mismatched credential")
	}
	must(t, change("old-demo"))
	next := f.device(t)
	if _, e = next.Login(ctx, x.Users[0].Email, "old-demo", "next"); e == nil {
		t.Fatal("old password accepted")
	}
	_, e = next.Login(ctx, x.Users[0].Email, pass, "next")
	must(t, e)
	countFC(t, f, "SELECT count(*) FROM accounts WHERE lower(email)=lower($1) AND NOT rekey", 1, x.Users[0].Email)
}

func TestFCBoardPrimaryOnly(t *testing.T) {
	f := migrationFixture(t)
	var calls, forwarded atomic.Int32
	other := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { forwarded.Add(1); w.WriteHeader(403) }))
	defer other.Close()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch calls.Add(1) {
		case 1:
			http.Redirect(w, r, other.URL+"/redirect", http.StatusTemporaryRedirect)
		case 2:
			w.WriteHeader(503)
		default:
			_ = json.NewEncoder(w).Encode(api.Session{Device: strings.Repeat("a", 48), Token: strings.Repeat("b", 48), Expires: time.Now().Unix() - 1})
		}
	}))
	defer srv.Close()
	c := f.device(t)
	c.Base = srv.URL
	c.HTTP = srv.Client()
	c.Origins = &client.Origins{}
	c.Origins.Set([]string{srv.URL, other.URL}, time.Now().Add(time.Hour).Unix())
	for _, token := range []string{"", "x", strings.Repeat("x", 4097), "sub_" + strings.Repeat("y", 40), "https://127.0.0.1/?token=" + strings.Repeat("z", 40)} {
		if _, e := c.ExchangeFCBoard(t.Context(), token, "new"); e == nil {
			t.Fatal("accepted invalid input")
		}
	}
	if calls.Load() != 0 {
		t.Fatal("submitted invalid input")
	}
	for i := int32(1); i <= 3; i++ {
		if _, e := c.ExchangeFCBoard(t.Context(), testDG, "new"); e == nil || c.Token != "" || forwarded.Load() != 0 || calls.Load() != i {
			t.Fatal("redirect, alternate or expired session accepted")
		}
	}
}
