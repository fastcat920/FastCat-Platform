package terminal

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/experience"
	"fastcat.local/platform/sdk/remote"
)

type liveIdentity struct{ key *ecdsa.PrivateKey }

func (k liveIdentity) PublicDER() []byte { b, _ := x509.MarshalPKIXPublicKey(k.key.Public()); return b }
func (k liveIdentity) SignMessage(input []byte) []byte {
	d := sha256.Sum256(input)
	b, _ := ecdsa.SignASN1(rand.Reader, k.key, d[:])
	return b
}

func TestActiveAPIChange(t *testing.T) {
	dsn := os.Getenv("FCP_TEST_DB")
	if dsn == "" {
		t.Skip("isolated local test database required")
	}
	ctx := t.Context()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	must(experience.Run(ctx, "127.0.0.1", dsn, true, func(s experience.Scene) error {
		p := s.Config
		pub, k, e := ed25519.GenerateKey(rand.Reader)
		must(e)
		boot := remote.Bootstrap{Deployment: "rotate-test", PublicKey: pub, Minimum: 1, URLs: []string{p.Base + "/oss/fastcat.json"}}
		must(s.API.ConfigurePublic(boot))
		now := time.Now()
		d := remote.Document{Format: remote.Format, Deployment: boot.Deployment, Issued: now.Unix(), Expires: now.Add(time.Hour).Unix(), API: p.Base, Sites: []string{p.Base}, Privacy: p.Base + "/privacy", Terms: p.Base + "/terms", Features: remote.Features{Latency: "number"}, Releases: []remote.Release{}}
		publish := func() {
			t.Helper()
			d.Revision++
			signed, e := remote.Sign(d, k)
			must(e)
			must(s.Admin.Do(ctx, "POST", "/v1/admin/releases", api.PublishConfig{Digest: d.Digest(), Previous: d.Revision - 1, Document: string(signed)}, nil))
		}
		publish()
		key, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		must(e)
		cfg, _ := json.Marshal(config{Name: "lab", Target: remote.Host("ios", "0.1.0", 1), OSS: &boot, Root: p.DER, TestTarget: p.Target})
		engine, e := New(string(cfg), liveIdentity{key}, "")
		must(e)
		defer engine.Close()

		var lookups, grants atomic.Int32
		other := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/v1/public/features":
				if r.Method != "GET" || r.Header.Get("Authorization") != "" || r.Header.Get("X-FCP-Platform") != "ios" {
					t.Error("public version check must stay anonymous on rotation")
				}
			case "/v1/client/network":
				lookups.Add(1)
			case "/v1/client/grants":
				grants.Add(1)
			default:
				t.Errorf("unexpected route %s", r.URL.Path)
			}
			s.Mux.ServeHTTP(w, r)
		}))
		defer other.Close()
		// Trust both local certificates just as a system CA pool would, without
		// disabling TLS verification or changing the QUIC server's test root.
		original := engine.c.HTTP.Transport.(*http.Transport)
		tr := original.Clone()
		tr.TLSClientConfig.RootCAs = original.TLSClientConfig.RootCAs.Clone()
		tr.TLSClientConfig.RootCAs.AddCert(other.Certificate())
		engine.c.HTTP.Transport = tr
		original.CloseIdleConnections()
		invoke := func(op string, args string) {
			t.Helper()
			var failure struct{ Error string }
			if json.Unmarshal([]byte(engine.Invoke(op, args)), &failure) != nil || failure.Error != "" {
				t.Fatalf("operation %s: %s", op, failure.Error)
			}
		}
		data, _ := json.Marshal(map[string]string{"email": p.Email, "password": p.Password})
		invoke("login", string(data))
		invoke("connect", `{"mode":"probe"}`)
		originalSession := engine.SavedSession()
		old, e := engine.active.Open(ctx, "tcp", p.Target)
		must(e)
		defer old.Close()
		defer old.CancelRead(0)
		d.API = other.URL
		d.Features.Latency = "icon"
		publish()
		invoke("health", "")
		if grants.Load() != 0 || lookups.Load() != 0 {
			t.Fatal("refreshed too early")
		}
		engine.feed.Checked = now.Add(-6 * time.Minute)
		invoke("health", "")
		if lookups.Load() != 1 || grants.Load() != 1 || engine.SavedSession() != originalSession || !strings.Contains(engine.SavedRemote(), other.URL) {
			t.Fatal("connection did not rotate exactly once", lookups.Load(), grants.Load())
		}
		must(old.SetDeadline(time.Now().Add(3 * time.Second)))
		originalPayload := bytes.Repeat([]byte("old channel"), 20)
		_, e = old.Write(originalPayload)
		must(e)
		response := make([]byte, len(originalPayload))
		_, e = io.ReadFull(old, response)
		must(e)
		if !bytes.Equal(response, originalPayload) {
			t.Fatal("lost the in-flight stream")
		}
		must(engine.echo(ctx))
		// A different signed revision with the same URL does not waste another grant.
		d.Features.Latency = "number"
		publish()
		invoke("remote", "")
		invoke("health", "")
		if grants.Load() != 1 || lookups.Load() != 1 {
			t.Fatal("same API reacquired the grant")
		}
		// Even packet flows outside the UI thread cannot renew or open a new
		// stream using an expired public configuration.
		engine.active.ApplyEndpoint(other.URL, time.Now().Add(-time.Second))
		if _, err := engine.active.Open(ctx, "tcp", p.Target); !errors.Is(err, api.Error{Code: "config_expired"}) {
			t.Fatal("expired endpoint still accepted streams", err)
		}
		if grants.Load() != 1 || lookups.Load() != 1 {
			t.Fatal("expired endpoint contacted the API")
		}
		return nil
	}))
}
