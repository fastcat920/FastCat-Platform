package client

import (
	"context"
	"crypto/x509"
	"errors"
	"net"
	"sort"
	"sync"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/network/protocol"
	"github.com/quic-go/quic-go"
)

var ErrUnavailable = errors.New("no healthy FastCat line")

type Result struct {
	Service string `json:"service,omitempty"`
	HTTP    int    `json:"http,omitempty"`
	Region  string `json:"region,omitempty"`
	Line    string `json:"line"`
	Stage   string `json:"stage"`
	Status  string `json:"status"`
	Millis  int64  `json:"ms"`
}
type Selection struct {
	Line    api.Line
	Conn    *quic.Conn
	Expires time.Time
	renew   time.Time
	Results []Result
}

func (s *Selection) Close() {
	if s != nil && s.Conn != nil {
		_ = s.Conn.CloseWithError(0, "closed")
	}
}
func classify(e error) string {
	var ae api.Error
	var de *net.DNSError
	var te x509.UnknownAuthorityError
	var name x509.HostnameError
	var ne net.Error
	switch {
	case errors.As(e, &ae):
		return ae.Code
	case errors.Is(e, context.Canceled):
		return "cancelled"
	case errors.As(e, &te), errors.As(e, &name):
		return "certificate"
	case errors.Is(e, protocol.ErrRejected):
		return "authorization"
	case errors.As(e, &de):
		return "dns"
	case errors.Is(e, context.DeadlineExceeded), errors.As(e, &ne) && ne.Timeout():
		return "timeout"
	}
	return "unreachable"
}

func (c Client) probe(ctx context.Context, l api.Line, roots *x509.CertPool, destination string) (*Selection, Result) {
	r := Result{Line: l.ID, Stage: "grant"}
	g, e := c.Grant(ctx, l.ID)
	if e != nil {
		r.Status = classify(e)
		return nil, r
	}
	start := time.Now()
	r.Stage = "quic"
	conn, e := protocol.Dial(ctx, l.Address, l.ServerName, roots, g.Token, c.Key)
	if e == nil && destination != "" {
		r.Stage = "destination"
		stream, err := protocol.Open(ctx, conn, "tcp", destination)
		e = err
		if e == nil {
			stream.CancelRead(0)
			_ = stream.Close()
		}
	}
	r.Millis = max(1, time.Since(start).Milliseconds())
	if e != nil {
		if conn != nil {
			conn.CloseWithError(0, "probe")
		}
		r.Status = classify(e)
		return nil, r
	}
	r.Status = "ok"
	return &Selection{Conn: conn, Line: l, Expires: time.Unix(g.Expires, 0)}, r
}

// Choose races authenticated candidates, preserving a report for each one.
// Selected latency excludes the control API. Never treats a UDP write alone
// as connectivity and never interprets a failed connection as a region.
func (c Client) Choose(ctx context.Context, candidates []api.Line, roots *x509.CertPool, target string, timeout time.Duration) (*Selection, error) {
	if timeout <= 0 {
		timeout = 6 * time.Second
	}
	var wg sync.WaitGroup
	slots := make(chan struct{}, 6)
	type outcome struct {
		conn   *Selection
		report Result
	}
	out := make([]outcome, len(candidates))
	for i, l := range candidates {
		wg.Go(func() {
			select {
			case slots <- struct{}{}:
			case <-ctx.Done():
				out[i].report = Result{Line: l.ID, Status: "cancelled", Stage: "grant"}
				return
			}
			defer func() { <-slots }()
			deadline, cancel := context.WithTimeout(ctx, timeout)
			defer cancel()
			out[i].conn, out[i].report = c.probe(deadline, l, roots, target)
		})
	}
	wg.Wait()
	sort.SliceStable(out, func(i, j int) bool {
		if (out[i].conn != nil) != (out[j].conn != nil) {
			return out[i].conn != nil
		}
		return out[i].report.Millis < out[j].report.Millis
	})
	s := &Selection{}
	for _, o := range out {
		if o.conn != nil {
			if s.Conn == nil && ctx.Err() == nil && o.conn.Conn.Context().Err() == nil {
				s.Conn = o.conn.Conn
				s.Line = o.conn.Line
				s.Expires = o.conn.Expires
			} else {
				o.conn.Close()
			}
		}
		s.Results = append(s.Results, o.report)
	}
	if ctx.Err() != nil {
		s.Close()
		return s, ctx.Err()
	}
	if s.Conn == nil {
		return s, ErrUnavailable
	}
	return s, nil
}
func (c Client) Network(ctx context.Context) (api.Network, error) {
	var nw api.Network
	e := c.Do(ctx, "GET", "/v1/client/network", nil, &nw)
	return nw, e
}
func Members(n api.Network, id string) []api.Line {
	if id == "" {
		return n.Lines
	}
	ids := map[string]bool{}
	for _, g := range n.Groups {
		if g.ID == id {
			for _, line := range g.Lines {
				ids[line] = true
			}
		}
	}
	var out []api.Line
	for _, l := range n.Lines {
		if ids[l.ID] {
			out = append(out, l)
		}
	}
	return out
}

func (nwTrust Trust) Pool() (*x509.CertPool, error) {
	if len(nwTrust) == 0 {
		return nil, nil
	}
	ca, e := x509.ParseCertificate(nwTrust)
	if e != nil || !ca.IsCA {
		return nil, errors.New("invalid network trust root")
	}
	p := x509.NewCertPool()
	p.AddCert(ca)
	return p, nil
}

type Trust []byte
