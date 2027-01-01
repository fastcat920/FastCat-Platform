package terminal

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"regexp"
	"slices"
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
	rows, _ := m.checkServices(ctx, n, "")
	return rows
}
func (m *Engine) checkServices(ctx context.Context, n api.Network, actual string) ([]client.Result, string) {
	link, closeLink := m.checkLink(actual)
	defer closeLink()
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
		return out, ""
	}
	total := len(n.Checks)
	if m.options.TestTarget == "" {
		total++
	}
	m.step("services", 0, total)
	var completed []client.Result
	var count sync.Mutex
	var wg sync.WaitGroup
	// Leave time for the exit sample and for returning completed rows if
	// several services time out. An explicit cancellation still stops the run.
	samples, stop := context.WithTimeout(ctx, 37*time.Second)
	defer stop()
	limit := make(chan struct{}, 2)
	for i, d := range n.Checks {
		wg.Go(func() {
			ctx := samples
			r := client.Result{Service: d.Name, Stage: "destination", Line: line.ID, Status: "timeout"}
			defer func() {
				if slices.Contains(builtins, d) {
					r.Stage = "media-" + d.Name
				}
				out[i] = r
				count.Lock()
				completed = append(completed, r)
				m.partialReport("mediaCheck", "services", len(n.Checks), completed)
				count.Unlock()
			}()
			select {
			case <-ctx.Done():
				return
			case limit <- struct{}{}:
			}
			defer func() { <-limit }()
			defer func() {
				if r.Region != "" || r.HTTP == 0 || r.Status == "unreachable" || !slices.Contains(builtins, d) || m.options.TestTarget != "" {
					return
				}
				for _, url := range regionalTargets(d.Name) {
					if ctx.Err() != nil {
						return
					}
					probe, finish := context.WithTimeout(ctx, 2*time.Second)
					sample := webProbe(probe, link, webTarget{d.Name, "region", url, 200})
					finish()
					if applyRegion(&r, sample) {
						break
					}
				}
			}()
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
			defer resp.Body.Close()
			r.HTTP = resp.StatusCode
			r.Status = "http"
			if r.HTTP >= 200 && r.HTTP < 300 {
				r.Status = "ok"
			}
			if index := slices.Index(builtins, d); index >= 0 {
				body, err := io.ReadAll(io.LimitReader(resp.Body, 512<<10))
				if err != nil {
					r.Status = probeErr(err)
					return
				}
				mediaResult(&r, string(body), resp.Header.Get("Location"))
				r.Stage = "media-" + d.Name
			}
			if v := resp.Header.Values("X-FastCat-Region"); len(v) == 1 && regionCode.MatchString(v[0]) {
				r.Region = v[0]
			}
		})
	}
	wg.Wait()
	region := ""
	if m.options.TestTarget == "" && ctx.Err() == nil {
		m.partialReport("mediaCheck", "region", len(n.Checks), out)
		trace := webProbe(ctx, link, webTarget{"出口地区", "region", "https://www.cloudflare.com/cdn-cgi/trace", 200})
		if trace.Line == line.ID && slices.IndexFunc(out, func(r client.Result) bool { return r.Line != line.ID }) < 0 {
			region = trace.Region
		}
		m.progress.Store(&toolProgress{Stage: "region", Done: total, Total: total, Items: append([]client.Result(nil), out...)})
	}
	return out, region
}
