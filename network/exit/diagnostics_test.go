package exit

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/testenv"
	"fastcat.local/platform/network/policy"
	"fastcat.local/platform/network/transit"
	"fastcat.local/platform/sdk/client"
)

func TestHTTPSCheckUsesLinePolicy(t *testing.T) {
	const host = "check.example.test"
	cert, roots, err := testenv.Identity(host)
	if err != nil {
		t.Fatal(err)
	}
	var hits atomic.Int32
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Method != "GET" || r.Host != host || r.TLS.ServerName != host || r.Header.Get("Authorization") != "" || r.Header.Get("X-FCP-Agent") != "" || r.Header.Get("Cookie") != "" {
			t.Errorf("unexpected request to probe target")
		}
		switch r.URL.Path {
		case "/online", "/v1/health":
			w.WriteHeader(204)
		case "/redirect":
			http.Redirect(w, r, "/online", 302)
		default:
			t.Errorf("unexpected request path %q", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
	srv.StartTLS()
	defer srv.Close()
	n := Node{Remote: client.Client{Base: "https://" + host, Agent: "exit-a", Token: "private-agent-token"}}
	engine, err := policy.New(policy.Config{Default: "deny", Rules: []policy.Rule{{Priority: 1, From: 443, Action: "exit:studio"}}}, map[string]transit.DialTarget{
		"studio": func(ctx context.Context, network, target string) (net.Conn, error) {
			if target != "203.0.113.8:443" {
				t.Errorf("unexpected pinned endpoint %s", target)
			}
			return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
		},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	n.Dial = func(ctx context.Context, line, network, target string) (net.Conn, error) {
		if line != "one" || network != "tcp" || target != host+":443" {
			t.Errorf("unexpected policy route %s %s %s", line, network, target)
			return nil, policy.ErrDenied
		}
		return engine.Dial(ctx, line, network, "203.0.113.8:443")
	}
	p := api.ProbePermit{Line: "one"}
	check := func(roots *x509.CertPool, state string, status int) {
		t.Helper()
		c := n.internet(t.Context(), p, roots)
		via := ""
		if status > 0 || state == "certificate" {
			via = "exit:studio"
		}
		if c.Via != via {
			t.Fatalf("want route %q, got %q", via, c.Via)
		}
		if c.Kind != "internet" || c.State != state || c.Status != status || (state != "not_configured" && (c.Target != host || c.MS <= 0)) {
			t.Fatalf("expected %s %d, got %+v", state, status, c)
		}
	}
	check(roots, "ok", 204)
	p.Target = &api.DiagnosticTarget{Name: "check", Host: host, Path: "/online"}
	check(roots, "ok", 204)
	check(x509.NewCertPool(), "certificate", 0)
	p.Target.Path = "/redirect"
	check(roots, "http", 302)
	for issue, state := range map[error]string{policy.ErrDenied: "policy", policy.ErrOutlet: "upstream", policy.ErrDNS: "dns", context.DeadlineExceeded: "timeout"} {
		n.Dial = func(context.Context, string, string, string) (net.Conn, error) { return nil, issue }
		check(roots, state, 0)
	}
	p.Target.Host = "127.0.0.1"
	check(roots, "not_configured", 0)
	p.Target = nil
	n.Remote.Base = "https://" + host + ":8443"
	check(roots, "not_configured", 0)
	if got := hits.Load(); got != 3 {
		t.Fatalf("redirect was followed or extra requests sent: %d", got)
	}
}

func TestProbeUsageFailureIsIsolated(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var p api.ProbeReceipt
		if r.URL.Path != "/v1/agent/diagnostic-usage" || r.Method != "POST" || r.Header.Get("X-FCP-Agent") != "exit-1" ||
			json.NewDecoder(r.Body).Decode(&p) != nil || string(p.Permit) != "trial" || p.Usage.Grant != "proof" || p.Usage.Up != api.ProbeBytes || p.Usage.Down != api.ProbeBytes {
			t.Error("wrong agent usage endpoint or payload")
		}
		hits.Add(1)
		_ = json.NewEncoder(w).Encode(api.Result{OK: false})
	}))
	defer srv.Close()
	l := Ledger{Dir: t.TempDir(), Remote: client.Client{Base: srv.URL, Agent: "exit-1"}}
	if err := l.Record("real-grant", 7, 11); err != nil {
		t.Fatal(err)
	}
	prior, err := os.ReadDir(l.Dir)
	if err != nil || len(prior) != 1 {
		t.Fatal("subscriber batch missing")
	}
	if l.check(t.Context(), []byte("trial"), "proof", api.ProbeBytes, api.ProbeBytes) == nil {
		t.Fatal("success without receipt")
	}
	after, err := os.ReadDir(l.Dir)
	if err != nil || len(after) != 1 || after[0].Name() != prior[0].Name() || hits.Load() != 1 {
		t.Fatal("probe changed subscriber batches or leaked files")
	}
}
