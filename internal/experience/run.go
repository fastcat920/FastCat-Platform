// Package experience launches a disposable dual-device lab. The only possible
// destination is a one-process local echo server. No production credentials.
package experience

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fastcat.local/platform/api"
	webui "fastcat.local/platform/apps/web"
	"fastcat.local/platform/internal/control"
	"fastcat.local/platform/internal/lab"
	"fastcat.local/platform/internal/testenv"
	"fastcat.local/platform/network/exit"
	"fastcat.local/platform/network/protocol"
	"fastcat.local/platform/sdk/client"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"time"
)

type Scene struct {
	Config lab.PairConfig
	API    *control.Server
	Mux    *http.ServeMux
	Admin  client.Client
	Done   <-chan error
}

func Run(ctx context.Context, ip, dsn string, demo bool, fn func(Scene) error) error {
	return run(ctx, ip, ip, dsn, demo, false, fn)
}

// RunDiagnostics adds a TLS service whose payload bytes are metered.
// Keep it separate from tests with a known fixed TCP/UDP byte count.
func RunDiagnostics(ctx context.Context, ip, dsn string, fn func(Scene) error) error {
	return run(ctx, ip, ip, dsn, true, true, fn)
}

// RunAndroidEmulator keeps the lab bound to host loopback while advertising
// the Android emulator's virtual host alias for HTTPS and QUIC.
func RunAndroidEmulator(ctx context.Context, dsn string, fn func(Scene) error) error {
	return run(ctx, "127.0.0.1", "10.0.2.2", dsn, true, true, fn)
}

func run(ctx context.Context, ip, advertised, dsn string, demo, diagnostics bool, fn func(Scene) error) (err error) {
	addr := net.ParseIP(ip)
	if !addr.IsLoopback() && !addr.IsPrivate() {
		return errors.New("private IP required")
	}
	endpoint := func(a net.Addr) string {
		if advertised == ip {
			return a.String()
		}
		_, port, _ := net.SplitHostPort(a.String())
		return net.JoinHostPort(advertised, port)
	}
	db, cleanup, e := testenv.Open(ctx, dsn)
	if e != nil {
		return e
	}
	defer func() { err = errors.Join(err, cleanup()) }()
	pub, k, e := ed25519.GenerateKey(rand.Reader)
	if e != nil {
		return e
	}
	svc := &control.Server{DB: db, Admin: testenv.Random(32), Key: k, TTL: 5 * time.Minute}
	if e = svc.Migrate(ctx); e != nil {
		return e
	}
	notifyCtx, stopNotices := context.WithCancel(ctx)
	defer stopNotices()
	go svc.RunNotifications(notifyCtx)
	mux := http.NewServeMux()
	if demo {
		svc.Simulation = true
		svc.MonthlyBudget = 15000
		webui.Register(mux)
		enablePayment(svc, mux)
	}
	svc.Register(mux)
	private := httptest.NewTLSServer(mux)
	defer private.Close()
	admin := client.Client{Base: private.URL, HTTP: private.Client(), Token: svc.Admin}
	ttl := 20 * time.Minute
	slots := 2
	quota := int64(1 << 20)
	name := "Dual"
	if demo {
		ttl = 2 * time.Hour
		slots = 12
		quota = 100 << 30
		name = "飞跃计划"
	}
	p := lab.PairConfig{Email: "pair@example.invalid", Password: testenv.Random(24)}
	if e = admin.Do(ctx, "POST", "/v1/admin/plans", api.Plan{ID: "pair", Name: name, Devices: slots, Quota: quota}, nil); e != nil {
		return e
	}
	if e = admin.Do(ctx, "POST", "/v1/admin/accounts", api.NewAccount{Email: p.Email, Password: p.Password, Plan: "pair", Expires: time.Now().Add(ttl).Unix()}, nil); e != nil {
		return e
	}

	var a api.Agent
	if e = admin.Do(ctx, "POST", "/v1/admin/agents", api.Agent{ID: "pair"}, &a); e != nil {
		return e
	}
	remote := admin
	remote.Agent = a.ID
	remote.Token = a.Secret

	leaf, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if e != nil {
		return e
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(2), IPAddresses: []net.IP{net.ParseIP(advertised)}, DNSNames: []string{"pair.fastcat.invalid", "check.fastcat.invalid"}, NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(ttl), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	p.DER, e = x509.CreateCertificate(rand.Reader, tmpl, tmpl, &leaf.PublicKey, leaf)
	if e != nil {
		return e
	}
	cert := tls.Certificate{Certificate: [][]byte{p.DER}, PrivateKey: leaf}
	check := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.Host != "check.fastcat.invalid" || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" || r.Header.Get("X-FCP-Proof") != "" {
			w.WriteHeader(400)
			return
		}
		switch r.URL.Path {
		case "/status":
			w.Header().Set("X-FastCat-Region", "ZZ")
			w.WriteHeader(204)
		case "/redirect":
			w.Header().Set("X-FastCat-Region", "untrusted text")
			http.Redirect(w, r, "https://check.fastcat.invalid/status", 302)
		default:
			w.WriteHeader(403)
		}
	}))
	check.TLS = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13}
	check.StartTLS()
	defer check.Close()
	if diagnostics {
		svc.Diagnostics = []api.DiagnosticTarget{{Name: "FastCat Lab", Host: "check.fastcat.invalid", Path: "/status"}}
	}
	public := http.NewServeMux()
	for _, path := range []string{"POST /v1/auth/login", "GET /v1/client/network", "POST /v1/client/grants", "GET /v1/account", "GET /v1/devices", "DELETE /v1/devices/{id}"} {
		public.Handle(path, mux)
	}
	var handler http.Handler = public
	if demo {
		handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if net.ParseIP(advertised).IsLoopback() && (r.URL.Path == "/v1/public/features" || strings.HasPrefix(r.URL.Path, "/lab/updates/")) {
				mux.ServeHTTP(w, r)
				return
			}
			if r.URL.Path == "/oss/fastcat.json" || r.URL.Path == "/oss/fastcat-v2.json" || (net.ParseIP(advertised).IsLoopback() && (r.URL.Path == "/v1/staff/login" || r.URL.Path == "/v1/admin/me" || r.URL.Path == "/v1/admin/logout" || r.URL.Path == "/v1/admin/inbox" || strings.HasPrefix(r.URL.Path, "/v1/admin/inbox/") || r.URL.Path == "/v1/admin/support" || strings.HasPrefix(r.URL.Path, "/v1/admin/support/"))) || r.URL.Path == "/v1/public/content" || strings.HasPrefix(r.URL.Path, "/v1/support/") || r.URL.Path == "/v1/client/overview" || strings.HasPrefix(r.URL.Path, "/v1/auth/") || strings.HasPrefix(r.URL.Path, "/v1/wallet") || strings.HasPrefix(r.URL.Path, "/v1/orders") || strings.HasPrefix(r.URL.Path, "/v1/store") || strings.HasPrefix(r.URL.Path, "/v1/account/") || r.URL.Path == "/v1/coupons" || r.URL.Path == "/v1/coupons/claim" || r.URL.Path == "/v1/marketing/version" || r.URL.Path == "/v1/marketing/read" {
				mux.ServeHTTP(w, r)
				return
			}
			public.ServeHTTP(w, r)
		})
	}
	server := &http.Server{Handler: handler, ReadTimeout: 8 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 15 * time.Second, TLSConfig: &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13}}
	ln, e := net.Listen("tcp", net.JoinHostPort(ip, "0"))
	if e != nil {
		return e
	}
	defer ln.Close()
	p.Base = "https://" + endpoint(ln.Addr())
	ch := make(chan error, 2)
	go func() { ch <- server.ServeTLS(ln, "", "") }()
	defer server.Close()
	echo, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		return e
	}
	defer echo.Close()
	p.Target = echo.Addr().String()
	udp, e := net.ListenPacket("udp4", "127.0.0.1:0")
	if e != nil {
		return e
	}
	defer udp.Close()
	go func() {
		var buf [512]byte
		for {
			n, peer, e := udp.ReadFrom(buf[:])
			if e != nil {
				return
			}
			_, _ = udp.WriteTo(buf[:n], peer)
		}
	}()
	go func() {
		for {
			c, e := echo.Accept()
			if e != nil {
				return
			}
			go func() {
				defer c.Close()
				_ = c.SetDeadline(time.Now().Add(10 * time.Second))
				_, _ = io.Copy(c, io.LimitReader(c, 512))
			}()
		}
	}()
	l, e := protocol.Listen(net.JoinHostPort(ip, "0"), cert)
	if e != nil {
		return e
	}
	defer l.Close()
	line := api.Line{ID: "pair", Name: "Pair", Address: endpoint(l.Addr()), ServerName: tmpl.DNSNames[0]}
	if e = admin.Do(ctx, "POST", "/v1/admin/lines", api.Provision{Line: line, Agent: a.ID, Plan: "pair"}, nil); e != nil {
		return e
	}
	if demo {
		if e = seed(ctx, admin, p.Email); e != nil {
			return e
		}
	}
	dir, e := os.MkdirTemp("", "pair-spool-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(dir)
	node := exit.Node{Remote: remote, Public: pub, Meter: &exit.Ledger{Dir: dir, Remote: remote}, Dial: echoOnly(p.Target, udp.LocalAddr().String(), check.Listener.Addr().String()), Poll: 250 * time.Millisecond}
	cctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); ch <- node.Run(cctx, l) }()
	defer func() { cancel(); <-done }()
	return fn(Scene{Config: p, API: svc, Mux: mux, Admin: admin, Done: ch})
}

// Only the test name (recovered from virtual DNS) and the original loopback
// TCP address are reachable. Neither family performs external resolution.
func echoOnly(tcp, udp, https string) exit.DialFunc {
	return func(ctx context.Context, line, network, target string) (net.Conn, error) {
		var dest string
		switch {
		case network == "tcp" && target == "check.fastcat.invalid:443":
			dest = https
		case network == "tcp" && (target == tcp || target == "probe.fastcat.invalid:443"):
			dest = tcp
		case network == "udp" && target == "probe.fastcat.invalid:443":
			dest = udp
		default:
			return nil, errors.New("target not permitted in lab")
		}
		return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, network, dest)
	}
}
