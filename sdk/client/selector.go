package client

import (
	"context"
	"crypto/x509"
	"errors"
	"net"
	"sort"

	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/racing"
	"fastcat.local/platform/network/protocol"
	"github.com/quic-go/quic-go"
)

var ErrUnavailable = errors.New("no healthy FastCat line")

type Result struct {
	Section string `json:"section,omitempty"`
	Detail  string `json:"detail,omitempty"`
	Value   string `json:"value,omitempty"`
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

// Choose races authenticated candidates, preserving a report for each one.
// Selected latency excludes the control API. Never treats a UDP write alone
// as connectivity and never interprets a failed connection as a region.
func (c Client) Choose(ctx context.Context, candidates []api.Line, roots *x509.CertPool, target string, timeout time.Duration) (*Selection, error) {
	return c.choose(ctx, candidates, roots, target, timeout, false, 6)
}

// Full diagnostics wait for every candidate. During repair one authorized
// path suffices. Cancel remaining work and close late successful handshakes.
func (c Client) choose(ctx context.Context, candidates []api.Line, roots *x509.CertPool, target string, timeout time.Duration, first bool, initial int) (*Selection, error) {
	attempts, stop := context.WithCancel(ctx)
	defer stop()
	if timeout <= 0 {
		timeout = 6 * time.Second
	}
	// Launch a small first wave for normal connections. A slow wave
	// expands after 350ms. Diagnostics still visit every candidate.
	type outcome struct {
		conn   *Selection
		report Result
	}
	out := make([]outcome, len(candidates))
	schedule(attempts, len(candidates), initial, first, func(call context.Context, i int) bool {
		deadline, cancel := context.WithTimeout(call, timeout)
		defer cancel()
		out[i].conn, out[i].report = c.probe(deadline, candidates[i], roots, target)
		return out[i].conn != nil && out[i].conn.Conn.Context().Err() == nil
	})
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
		if o.report.Stage != "" {
			s.Results = append(s.Results, o.report)
		}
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
	if e == nil && !validRouting(nw) {
		return api.Network{}, errors.New("invalid client routing")
	}
	if e == nil {
		c.Rules.Poll(c, nw.Library, false)
	}
	return nw, e
}
func Members(n api.Network, id string) []api.Line {
	if id == "" {
		return n.Lines
	}
	ids := map[string]bool{}
	found := false
	for _, g := range n.Groups {
		if g.ID == id {
			found = true
			for _, line := range g.Lines {
				ids[line] = true
			}
		}
	}
	var out []api.Line
	for _, l := range n.Lines {
		// An installed VPN profile may still name the former group. Keep
		// it pinned to that exact authorized line, never to the whole list.
		if ids[l.ID] || (!found && l.ID == id) {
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

type destinationError struct{ error }

func (e destinationError) Unwrap() error { return e.error }

// Line selection and the list's latency measurements must follow the same
// primary, GTM fallback and parallel-entry policy.
func entranceOrder(l api.Line) ([]string, time.Duration) {
	addresses := []string{l.Address}
	delay := 500 * time.Millisecond
	if options := l.Entrances; options != nil {
		addresses = append(addresses, options.Fallback[:min(len(options.Fallback), 8)]...)
		if options.Race {
			delay = 0
		}
	}
	return addresses, delay
}

// Physical entrances reach the same exit. Get a single grant for the selected
// logical line; every connection still proves device possession on its own TLS session.
func (c Client) openLine(ctx context.Context, l api.Line, roots *x509.CertPool, destination string) (*Selection, Result, error) {
	r := Result{Line: l.ID, Stage: "grant"}
	g, e := c.Grant(ctx, l.ID)
	if e != nil {
		r.Status = classify(e)
		return nil, r, e
	}
	ctx = protocol.WithEntryLookup(ctx, c.EntryDNS)
	addresses, delay := entranceOrder(l)
	l.Entrances = nil
	start := time.Now()
	r.Stage = "quic"
	var downstream destinationError
	selected, e := racing.First(ctx, addresses, delay, func(ctx context.Context, addr string) (*Selection, error) {
		candidate := l
		candidate.Address = addr
		token := g.Token
		if len(g.Via) > 0 {
			if proof, ok := g.Via[api.Hash([]byte(addr))]; ok {
				token = proof
			}
		}
		conn, err := protocol.Dial(ctx, addr, candidate.ServerName, roots, token, c.Key)
		if err != nil {
			return nil, err
		}
		if destination != "" {
			stream, err := protocol.Open(ctx, conn, "tcp", destination)
			if err != nil {
				_ = conn.CloseWithError(0, "probe")
				return nil, destinationError{err}
			}
			stream.CancelRead(0)
			_ = stream.Close()
		}
		return &Selection{Conn: conn, Line: candidate, Expires: time.Unix(g.Expires, 0)}, nil
	}, (*Selection).Close)
	if destination != "" && (e == nil || errors.As(e, &downstream)) {
		r.Stage = "destination"
	}
	r.Millis = max(1, time.Since(start).Milliseconds())
	r.Status = "ok"
	if e != nil {
		r.Status = classify(e)
	}
	return selected, r, e
}

func (c Client) probe(ctx context.Context, l api.Line, roots *x509.CertPool, destination string) (*Selection, Result) {
	sel, r, _ := c.openLine(ctx, l, roots, destination)
	return sel, r
}

// All workers finish before returning, including late successful dials.
func schedule(ctx context.Context, total, initial int, first bool, probe func(context.Context, int) bool) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	results := make(chan bool, 6)
	next, active := 0, 0
	limit := initial
	fill := func() {
		for active < limit && next < total && ctx.Err() == nil {
			i := next
			next++
			active++
			go func() { results <- probe(ctx, i) }()
		}
	}
	fill()
	timer := time.NewTimer(350 * time.Millisecond)
	defer timer.Stop()
	won := false
	for active > 0 {
		select {
		case ok := <-results:
			active--
			if first && ok {
				won = true
				cancel()
			}
			if !won {
				if initial == 1 && active == 0 {
					limit = 3
				}
				fill()
			}
		case <-timer.C:
			limit = 6
			fill()
		}
	}
}
