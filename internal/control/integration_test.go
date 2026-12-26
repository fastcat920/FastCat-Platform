package control_test

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/control"
	"fastcat.local/platform/internal/testenv"
	"fastcat.local/platform/network/exit"
	"fastcat.local/platform/network/protocol"
	"fastcat.local/platform/sdk/client"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/quic-go/quic-go"
)

type signer struct{ k *ecdsa.PrivateKey }

func (s signer) PublicKey() ([]byte, error) { return x509.MarshalPKIXPublicKey(&s.k.PublicKey) }
func (s signer) Sign(b []byte) ([]byte, error) {
	d := sha256.Sum256(b)
	return ecdsa.SignASN1(rand.Reader, s.k, d[:])
}

func must(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}
func expect(t *testing.T, b bool, format string, args ...any) {
	t.Helper()
	if !b {
		t.Fatalf(format, args...)
	}
}
func eventually(t *testing.T, timeout time.Duration, condition func() bool) {
	t.Helper()
	end := time.Now().Add(timeout)
	for time.Now().Before(end) {
		if condition() {
			return
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatal("condition timed out")
}

const (
	mail = "device-test@example.invalid"
	pass = "One-local-fixture-password"
)

type fixture struct {
	svc           *control.Server
	admin, remote client.Client
	db            *pgxpool.Pool
	server        *httptest.Server
	line          api.Line
}

func newFixture(t *testing.T, ttl time.Duration) *fixture {
	t.Helper()
	dsn := os.Getenv("FCP_TEST_DB")
	if dsn == "" {
		t.Skip("run the PostgreSQL gate with FCP_TEST_DB")
	}
	ctx := t.Context()
	db, cleanup, e := testenv.Open(ctx, dsn)
	must(t, e)
	t.Cleanup(func() {
		if err := cleanup(); err != nil {
			t.Error(err)
		}
	})
	_, k, e := ed25519.GenerateKey(rand.Reader)
	must(t, e)
	svc := &control.Server{DB: db, Admin: hex.EncodeToString(secureRandom(32)), Key: k, TTL: ttl}
	must(t, svc.Migrate(ctx))
	must(t, svc.Migrate(ctx))
	mux := http.NewServeMux()
	svc.Register(mux)
	server := httptest.NewTLSServer(mux)
	t.Cleanup(server.Close)
	admin := client.Client{Base: server.URL, HTTP: server.Client(), Token: svc.Admin}
	must(t, admin.Do(ctx, "POST", "/v1/admin/plans", api.Plan{ID: "test", Name: "双设备", Devices: 2, Quota: 1 << 30}, nil))
	must(t, admin.Do(ctx, "POST", "/v1/admin/accounts", api.NewAccount{Email: mail, Password: pass, Plan: "test", Expires: time.Now().Add(3 * time.Hour).Unix()}, nil))
	var agent api.Agent
	must(t, admin.Do(ctx, "POST", "/v1/admin/agents", api.Agent{ID: "exit"}, &agent))
	remote := admin
	remote.Token = agent.Secret
	remote.Agent = agent.ID
	return &fixture{svc: svc, admin: admin, remote: remote, db: db, server: server}
}
func secureRandom(n int) []byte { b := make([]byte, n); rand.Read(b); return b }
func (f *fixture) device(t *testing.T) client.Client {
	k, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	must(t, e)
	return client.Client{Base: f.server.URL, HTTP: f.server.Client(), Key: signer{k}}
}
func (f *fixture) publish(t *testing.T, addr string) {
	f.line = api.Line{ID: "direct", Address: addr, Name: "香港直连", ServerName: "example.com"}
	must(t, f.admin.Do(t.Context(), "POST", "/v1/admin/lines", api.Provision{Line: f.line, Agent: "exit", Plan: "test"}, nil))
}
func TestRegistrationRace(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	var wg sync.WaitGroup
	results := make(chan error, 8)
	for range 8 {
		c := f.device(t)
		wg.Go(func() { _, e := c.Login(ctx, mail, pass, "parallel"); results <- e })
	}
	wg.Wait()
	close(results)
	ok, denied := 0, 0
	for e := range results {
		switch {
		case e == nil:
			ok++
		case errors.Is(e, api.Error{Code: "device_limit"}):
			denied++
		default:
			t.Fatal(e)
		}
	}
	expect(t, ok == 2 && denied == 6, "concurrent: %d %d", ok, denied)
}
func TestAuthz(t *testing.T) {
	f := newFixture(t, time.Minute)
	f.publish(t, "127.0.0.1:1234")
	a, b := f.device(t), f.device(t)
	ctx := t.Context()
	_, e := a.Login(ctx, mail, pass, "one")
	must(t, e)
	old := a
	_, e = a.Login(ctx, mail, pass, "same-device")
	must(t, e)
	expect(t, old.Do(ctx, "GET", "/v1/account", nil, nil) != nil, "old token usable")
	b.Token = a.Token
	expect(t, b.Do(ctx, "GET", "/v1/account", nil, nil) != nil, "token copied")
	var nw api.Network
	must(t, a.Do(ctx, "GET", "/v1/client/network", nil, &nw))
	// Provisioning without an override uses the billing default of 1x.
	wantLine := f.line
	wantLine.RateBP = 10000
	expect(t, len(nw.Lines) == 1 && nw.Lines[0] == wantLine, "unexpected authorized lines %+v, want %+v", nw.Lines, wantLine)
	r, e := a.Request(ctx, "GET", "/v1/client/network", nil)
	must(t, e)
	r.Header.Set("If-None-Match", "\""+nw.Version+"\"")
	for _, want := range []int{304, 401} {
		resp, e := a.HTTP.Do(r.Clone(ctx))
		must(t, e)
		resp.Body.Close()
		expect(t, resp.StatusCode == want, "expected %d got %d", want, resp.StatusCode)
	}
	_, e = a.Grant(ctx, "forbidden")
	expect(t, errors.Is(e, api.Error{Code: "no_access"}), "wrong line %v", e)
	g, e := a.Grant(ctx, "direct")
	must(t, e)
	must(t, a.Do(ctx, "POST", "/v1/auth/logout", nil, nil))
	var snap api.Snapshot
	must(t, f.remote.Do(ctx, "GET", "/v1/agent/state", nil, &snap))
	expect(t, len(snap.Active) == 0, "logout remained active")
	usage := api.Usage{ID: "retry", Grant: g.ID, Up: 30, Down: 40}
	var wg sync.WaitGroup
	for range 12 {
		wg.Go(func() {
			if err := f.remote.Do(ctx, "POST", "/v1/agent/usage", usage, nil); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	usage.Up++
	expect(t, errors.Is(f.remote.Do(ctx, "POST", "/v1/agent/usage", usage, nil), api.Error{Code: "conflict"}), "changed replay accepted")
	_, e = a.Login(ctx, mail, pass, "returning")
	must(t, e)
	var profile api.Account
	must(t, a.Do(ctx, "GET", "/v1/account", nil, &profile))
	expect(t, profile.Used == 70, "duplicate ledger %d", profile.Used)
}
func echo(t *testing.T) (string, string) {
	tcp, e := net.Listen("tcp", "127.0.0.1:0")
	must(t, e)
	t.Cleanup(func() { tcp.Close() })
	udp, e := net.ListenPacket("udp", "127.0.0.1:0")
	must(t, e)
	t.Cleanup(func() { udp.Close() })
	go func() {
		for {
			c, e := tcp.Accept()
			if e != nil {
				return
			}
			go func() { defer c.Close(); _, _ = io.Copy(c, c) }()
		}
	}()
	go func() {
		b := make([]byte, 1500)
		for {
			n, a, e := udp.ReadFrom(b)
			if e != nil {
				return
			}
			_, _ = udp.WriteTo(b[:n], a)
		}
	}()
	return tcp.Addr().String(), udp.LocalAddr().String()
}
func roundtrip(t *testing.T, c *quic.Conn, target string, udp bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	network := "tcp"
	if udp {
		network = "udp"
	}
	s, e := protocol.Open(ctx, c, network, target)
	must(t, e)
	defer s.Close()
	defer s.CancelRead(0)
	s.SetDeadline(time.Now().Add(3 * time.Second))
	b := secureRandom(811)
	buf := make([]byte, len(b))
	if udp {
		must(t, protocol.WritePacket(s, b))
		_, e = protocol.ReadPacket(s, buf)
	} else {
		_, e = s.Write(b)
		must(t, e)
		_, e = io.ReadFull(s, buf)
	}
	must(t, e)
	expect(t, bytes.Equal(buf, b), "payload corrupted")
}
func (f *fixture) node(t *testing.T, addresses ...string) *x509.CertPool {
	tlsCert := f.server.TLS.Certificates[0]
	l, e := protocol.Listen("127.0.0.1:0", tls.Certificate{Certificate: tlsCert.Certificate, PrivateKey: tlsCert.PrivateKey})
	must(t, e)
	f.publish(t, l.Addr().String())
	roots := x509.NewCertPool()
	roots.AddCert(f.server.Certificate())
	set := map[string]bool{}
	for _, a := range addresses {
		set[a] = true
	}
	node := exit.Node{Remote: f.remote, Public: f.svc.Key.Public().(ed25519.PublicKey), Meter: &exit.Ledger{Dir: t.TempDir(), Remote: f.remote}, Poll: 90 * time.Millisecond, MaxStale: time.Second, Dial: exit.Only(set)}
	ch := make(chan error, 1)
	ctx, cancel := context.WithCancel(t.Context())
	go func() { ch <- node.Run(ctx, l) }()
	t.Cleanup(func() {
		cancel()
		select {
		case e := <-ch:
			if e != nil {
				t.Error(e)
			}
		case <-time.After(3 * time.Second):
			t.Error("agent failed to stop")
		}
	})
	return roots
}
func TestTwoDevices(t *testing.T) {
	f := newFixture(t, time.Minute)
	tcp, udp := echo(t)
	roots := f.node(t, tcp, udp)
	ctx := t.Context()
	a, b, c := f.device(t), f.device(t), f.device(t)
	one, e := a.Login(ctx, mail, pass, "Android")
	must(t, e)
	_, e = b.Login(ctx, mail, pass, "iOS")
	must(t, e)
	_, e = c.Login(ctx, mail, pass, "third")
	expect(t, errors.Is(e, api.Error{Code: "device_limit"}), "limit %v", e)
	g, e := a.Grant(ctx, f.line.ID)
	must(t, e)
	_, e = protocol.Dial(ctx, f.line.Address, f.line.ServerName, roots, g.Token, b.Key)
	expect(t, errors.Is(e, protocol.ErrRejected), "copied grant %v", e)
	ca, e := protocol.Dial(ctx, f.line.Address, f.line.ServerName, roots, g.Token, a.Key)
	must(t, e)
	defer ca.CloseWithError(0, "done")
	cb, e := b.Connect(ctx, f.line, roots)
	must(t, e)
	defer cb.CloseWithError(0, "done")
	roundtrip(t, ca, tcp, false)
	roundtrip(t, cb, udp, true)
	_, e = protocol.Open(ctx, cb, "tcp", "127.0.0.1:2")
	expect(t, e != nil, "unlisted target allowed")
	start := time.Now()
	must(t, b.Do(ctx, "DELETE", "/v1/devices/"+one.Device, nil, nil))
	select {
	case <-ca.Context().Done():
		t.Log("live revocation", time.Since(start))
	case <-time.After(2 * time.Second):
		t.Fatal("revocation timeout")
	}
	roundtrip(t, cb, tcp, false)
	expect(t, a.Do(ctx, "GET", "/v1/account", nil, nil) != nil, "revoked API session valid")
	_, e = protocol.Dial(ctx, f.line.Address, f.line.ServerName, roots, g.Token, a.Key)
	expect(t, errors.Is(e, protocol.ErrRejected), "revoked token reused")
	_, e = c.Login(ctx, mail, pass, "new slot")
	must(t, e)
	var profile api.Account
	eventually(t, 6*time.Second, func() bool {
		must(t, b.Do(ctx, "GET", "/v1/account", nil, &profile))
		return profile.Used == 6*811
	})
	t.Log("exact byte count", profile.Used)
}
func TestDisconnectedExpiry(t *testing.T) {
	f := newFixture(t, 4*time.Second)
	tcp, _ := echo(t)
	roots := f.node(t, tcp)
	a := f.device(t)
	_, e := a.Login(t.Context(), mail, pass, "offline")
	must(t, e)
	c, e := a.Connect(t.Context(), f.line, roots)
	must(t, e)
	f.server.Close()
	roundtrip(t, c, tcp, false)
	select {
	case <-c.Context().Done():
	case <-time.After(5 * time.Second):
		t.Fatal("grant did not expire while offline")
	}
}
