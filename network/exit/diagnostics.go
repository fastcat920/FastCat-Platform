package exit

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/network/policy"
	"fastcat.local/platform/network/protocol"
	"github.com/quic-go/quic-go"
)

// Accept exactly one fixed-size challenge, no destination or command from the
// stream. Return a bounded echo and two independent observations.
func (n *Node) diagnose(parent context.Context, c *quic.Conn, p api.ProbePermit, token []byte) {
	ctx, cancel := context.WithTimeout(parent, 8*time.Second)
	defer cancel()
	s, e := c.AcceptStream(ctx)
	if e != nil || s.StreamID() != 4 {
		return
	}
	deadline, _ := ctx.Deadline()
	_ = s.SetDeadline(deadline)
	defer s.CancelRead(0)
	var challenge [api.ProbeBytes]byte
	up, e := io.ReadFull(s, challenge[:])
	if e != nil {
		return
	}
	down, e := s.Write(challenge[:up])
	if e != nil || down != up {
		return
	}

	external := make(chan api.RouteCheck, 1)
	go func() { external <- n.internet(ctx, p, nil) }()
	start := time.Now()
	meter := api.RouteCheck{Kind: "meter", Up: int64(up), Down: int64(down), State: "ok"}
	meterCtx, stop := context.WithTimeout(ctx, 3*time.Second)
	if err := n.Meter.check(meterCtx, token, p.ID, meter.Up, meter.Down); err != nil {
		meter.State = "meter"
	}
	stop()
	meter.MS = max(1, time.Since(start).Milliseconds())
	// Deliver the required meter result before waiting on the optional website.
	enc := json.NewEncoder(s)
	if enc.Encode(meter) != nil || enc.Encode(<-external) != nil || s.Close() != nil {
		return
	}
	// Wait for the caller to receive the reply before closing the QUIC session.
	var end [1]byte
	_, _ = s.Read(end[:])
}

// Only the operator-selected first HTTPS check or the Agent's own public
// control endpoint can be used. Never follow redirects or send credentials.
func (n *Node) internet(ctx context.Context, p api.ProbePermit, roots *x509.CertPool) (check api.RouteCheck) {
	check = api.RouteCheck{Kind: "internet", State: "not_configured"}
	target := p.Target
	if target == nil {
		base, err := url.Parse(n.Remote.Base)
		if err != nil || base.Scheme != "https" || base.User != nil || (base.Port() != "" && base.Port() != "443") {
			return
		}
		target = &api.DiagnosticTarget{Name: "面板健康检查", Host: base.Hostname(), Path: "/v1/health"}
	}
	if !api.CheckTargets([]api.DiagnosticTarget{*target}) {
		return
	}
	check.Target = target.Host
	start := time.Now()
	defer func() { check.MS = max(1, time.Since(start).Milliseconds()) }()
	ctx, cancel := context.WithTimeout(ctx, 3500*time.Millisecond)
	defer cancel()
	ctx, selected := policy.TraceEgress(ctx)
	defer func() { check.Via = selected() }()
	tr := &http.Transport{
		DisableKeepAlives: true, DisableCompression: true, MaxResponseHeaderBytes: 16 << 10,
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots},
		// Keep the request's own bounded lifetime for both DNS and the policy
		// dial, even if net/http decouples the transport dial from the request.
		DialContext: func(_ context.Context, network, addr string) (net.Conn, error) {
			if addr != net.JoinHostPort(target.Host, "443") {
				return nil, policy.ErrDenied
			}
			return n.Dial(ctx, p.PolicyID(), "tcp", addr)
		},
	}
	defer tr.CloseIdleConnections()
	check.State = "unreachable"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+target.Host+target.Path, nil)
	if err != nil {
		return
	}
	resp, err := tr.RoundTrip(req)
	if err != nil {
		switch {
		case errors.Is(err, policy.ErrDenied):
			check.State = "policy"
		case errors.Is(err, policy.ErrDNS):
			check.State = "dns"
		case errors.Is(err, policy.ErrOutlet):
			check.State = "upstream"
		default:
			check.State = protocol.CheckError(err)
		}
		return
	}
	defer resp.Body.Close()
	check.Status = resp.StatusCode
	check.State = "http"
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		check.State = "ok"
	}
	return
}
