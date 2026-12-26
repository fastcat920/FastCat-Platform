package terminal

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"regexp"
	"sync"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/network/packet"
	"fastcat.local/platform/sdk/client"
)

var regionCode = regexp.MustCompile(`^[A-Z]{2}$`)

// Service checks go over the selected line. An app outside the OS tunnel
// process opens its own authenticated, short-lived probe on the chosen line
// or group. A region is displayed only when returned by that HTTPS service.
func (m *Engine) serviceChecks(ctx context.Context, n api.Network) []client.Result {
	link := m.active
	if link == nil {
		fallback, err := m.roots(api.Network{})
		if err != nil {
			return nil
		}
		link = &client.Connection{API: m.c, Line: m.sess.PreferredLine, Group: m.sess.PreferredGroup, FallbackRoots: fallback, Timeout: 4 * time.Second}
		if m.feed != nil {
			link.ApplyEndpoint(m.c.Base, time.Unix(m.feed.Last.Expires, 0))
		}
		defer link.Close()
	}
	var labRoots *x509.CertPool
	if m.options.TestTarget != "" {
		labRoots, _ = m.roots(api.Network{})
	}
	out := make([]client.Result, len(n.Checks))
	line, err := link.Connect(ctx)
	if err != nil {
		for i, d := range n.Checks {
			out[i] = client.Result{Service: d.Name, Stage: "quic", Status: "unreachable"}
		}
		return out
	}
	var wg sync.WaitGroup
	limit := make(chan struct{}, 2)
	for i, d := range n.Checks {
		wg.Go(func() {
			r := client.Result{Service: d.Name, Stage: "destination", Line: line.ID, Status: "timeout"}
			defer func() { out[i] = r }()
			select {
			case <-ctx.Done():
				return
			case limit <- struct{}{}:
			}
			defer func() { <-limit }()
			child, cancel := context.WithTimeout(ctx, 4*time.Second)
			defer cancel()
			start := time.Now()
			stream, err := link.OpenProbe(child, "tcp", d.Host+":443")
			if err != nil {
				if child.Err() == nil {
					r.Status = "unreachable"
				}
				return
			}
			// The transport read loop can outlive RoundTrip. Finish both
			// halves deterministically before reporting a freed probe slot.
			defer stream.CancelRead(0)
			defer stream.CancelWrite(0)
			r.Line = stream.Line()
			transport := &http.Transport{DisableKeepAlives: true, DisableCompression: true, MaxResponseHeaderBytes: 16 << 10,
				TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: labRoots},
				DialContext: func(c context.Context, network, addr string) (net.Conn, error) {
					if network != "tcp" || addr != d.Host+":443" {
						return nil, invalid
					}
					return tunnel{packet.Stream{TrackedStream: stream}}, nil
				},
			}
			defer transport.CloseIdleConnections()
			req, e := http.NewRequestWithContext(child, "GET", "https://"+d.Host+d.Path, nil)
			if e != nil {
				r.Status = "unreachable"
				return
			}
			req.Header.Set("User-Agent", "FastCat-Diagnostic/1")
			// RoundTrip never follows redirects and has no application cookies.
			resp, e := transport.RoundTrip(req)
			r.Millis = max(1, time.Since(start).Milliseconds())
			if e != nil {
				var cert *tls.CertificateVerificationError
				var ne net.Error
				switch {
				case errors.As(e, &cert):
					r.Status = "certificate"
				case errors.As(e, &ne) && ne.Timeout(), errors.Is(e, context.DeadlineExceeded):
					r.Status = "timeout"
				default:
					r.Status = "unreachable"
				}
				return
			}
			resp.Body.Close()
			r.HTTP = resp.StatusCode
			r.Status = "http"
			if r.HTTP >= 200 && r.HTTP < 300 {
				r.Status = "ok"
			}
			if v := resp.Header.Values("X-FastCat-Region"); len(v) == 1 && regionCode.MatchString(v[0]) {
				r.Region = v[0]
			}
		})
	}
	wg.Wait()
	return out
}
