package service

import (
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/netip"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/network/exit"
	"fastcat.local/platform/network/front"
	"fastcat.local/platform/network/policy"
	"fastcat.local/platform/network/protocol"
	"fastcat.local/platform/network/transit"
	"fastcat.local/platform/sdk/client"

	"golang.org/x/sync/errgroup"
)

type Host struct {
	Remote   client.Client
	Public   ed25519.PublicKey
	Cert     tls.Certificate
	Roots    *x509.CertPool
	StateDir string
	Role     string
	Port     int // nonzero for a reserved machine listener
	// PermitLocal can only be set locally, for a specific address.
	PermitLocal []netip.Prefix
	Poll        time.Duration
}
type running struct {
	spec  Spec
	done  chan struct{}
	stop  context.CancelFunc
	err   error
	node  *exit.Node
	front *front.Forwarder
	links []api.LinkSample
}

func (p *running) close() {
	if p == nil {
		return
	}
	p.stop()
	<-p.done
}
func (p *running) alive() bool {
	if p == nil {
		return false
	}
	select {
	case <-p.done:
		return false
	default:
		return true
	}
}
func (h *Host) peer(name string) transit.Peer {
	return transit.Peer{Cert: h.Cert, Roots: h.Roots, Name: name}
}
func (h *Host) policies(ctx context.Context, s Spec) (map[string]*policy.Engine, error) {
	links := map[string]transit.DialTarget{}
	for name, link := range s.Outlets {
		if h.Roots == nil {
			return nil, transit.ErrLink
		}
		links[name] = h.peer(link.Peer).OutletDial(link.Address)
	}
	engines := map[string]*policy.Engine{}
	for id, c := range s.Policies {
		engine, e := policy.New(c, links, h.PermitLocal)
		if e != nil {
			return nil, e
		}
		if tag, ok := strings.CutPrefix(c.Default, "bundle:"); ok {
			if tag == "" || strings.ContainsAny(tag, "/?#.%") {
				return nil, ErrConfig
			}
			if ctx == nil {
				continue
			}
			if err := engine.Follow(ctx, h.StateDir, links, h.PermitLocal, func(ctx context.Context) (policy.Snapshot, error) {
				var data policy.Snapshot
				err := h.Remote.Do(ctx, "GET", "/v1/agent/egress/"+tag, nil, &data)
				return data, err
			}); err != nil {
				return nil, err
			}
		}
		engines[id] = engine
	}
	return engines, nil
}
func (h *Host) start(parent context.Context, s Spec) (*running, error) {
	if s.Role != h.Role || h.StateDir == "" {
		return nil, ErrConfig
	}
	ctx, cancel := context.WithCancel(parent)
	started := false
	defer func() {
		if !started {
			cancel()
		}
	}()
	engines, e := h.policies(ctx, s)
	if e != nil {
		return nil, e
	}
	p := &running{spec: s, done: make(chan struct{}), stop: cancel}
	var fn func() error
	defer func() {
		if fn == nil {
			cancel()
		}
	}()
	switch s.Role {
	case "exit":
		ln, release, e := protocol.ListenManaged(s.Listen, h.Cert)
		if e != nil {
			return nil, e
		}
		n := &exit.Node{Remote: h.Remote, Public: h.Public, Meter: &exit.Ledger{Dir: filepath.Join(h.StateDir, "usage"), Remote: h.Remote}, Poll: h.Poll, BytesPerSecond: s.BytesPerSecond,
			AcceptLine: func(line string) bool { return engines[line] != nil },
			Dial: func(c context.Context, line, network, target string) (net.Conn, error) {
				engine := engines[line]
				if engine == nil {
					return nil, api.Denied
				}
				return engine.Dial(c, line, network, target)
			}}
		p.node = n
		fn = func() error { defer release(); return n.Run(ctx, ln) }
	case "front":
		if s.Endpoint.Peer != "" && h.Roots == nil {
			return nil, transit.ErrLink
		}
		l, e := net.ListenPacket("udp", s.Listen)
		if e != nil {
			return nil, e
		}
		f := &front.Forwarder{Target: s.Endpoint.Address, Capacity: s.Capacity}
		if s.Endpoint.Peer != "" {
			pr := h.peer(s.Endpoint.Peer)
			f.Peer = &pr
		}
		p.spec.Listen = l.LocalAddr().String()
		p.front = f
		fn = func() error { return f.Run(ctx, l) }
	case "tunnel", "outlet":
		pr := h.peer(s.Endpoint.Peer)
		if h.Roots == nil || len(h.Cert.Certificate) == 0 {
			return nil, transit.ErrLink
		}
		l, e := net.Listen("tcp", s.Listen)
		if e != nil {
			return nil, e
		}
		if s.Role == "tunnel" && s.NextPeer != "" {
			fn = func() error { return pr.ServeRelay(ctx, l, s.Endpoint.Address, h.peer(s.NextPeer)) }
		} else if s.Role == "tunnel" {
			fn = func() error { return pr.ServeTunnel(ctx, l, s.Endpoint.Address) }
		} else {
			fn = func() error {
				return pr.ServeOutlet(ctx, l, func(c context.Context, network, target string) (net.Conn, error) {
					return engines["default"].Dial(c, "default", network, target)
				})
			}
		}
	default:
		return nil, ErrConfig
	}
	started = true
	go func() { defer cancel(); defer close(p.done); p.err = fn() }()
	return p, nil
}

func (h *Host) probe(ctx context.Context, p *running) error {
	if !p.alive() {
		return errors.New("stopped")
	}
	p.links = nil
	if p.node != nil && !p.node.Available() {
		return errors.New("state not ready")
	}
	s := p.spec
	if s.Role == "outlet" {
		return nil
	}
	addr := s.Listen
	if s.Role == "tunnel" {
		addr = s.Endpoint.Address
	}
	if a, e := netip.ParseAddrPort(addr); e == nil && a.Addr().IsUnspecified() {
		local := netip.MustParseAddr("127.0.0.1")
		if a.Addr().Is6() {
			local = netip.IPv6Loopback()
		}
		addr = netip.AddrPortFrom(local, a.Port()).String()
	}
	if s.ProbeName == "" {
		return ErrConfig
	}
	ctx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()
	if h.Port != 0 && s.Role == "exit" && len(s.Outlets) > 0 {
		// A single failed outlet must not cancel samples of the remaining links.
		var group errgroup.Group
		p.links = make([]api.LinkSample, len(s.Outlets))
		i := 0
		for _, link := range s.Outlets {
			idx := i
			i++
			group.Go(func() error {
				start := time.Now()
				err := h.peer(link.Peer).ProbeOutlet(ctx, link.Address)
				p.links[idx] = sampleLink(link.Peer, time.Since(start), err)
				return err
			})
		}
		if group.Wait() != nil {
			return policy.ErrOutlet
		}
	}
	start := time.Now()
	if s.Role == "tunnel" && s.NextPeer != "" {
		c, err := h.peer(s.NextPeer).Dial(ctx, transit.Tunnel, s.Endpoint.Address)
		p.links = []api.LinkSample{sampleLink(s.NextPeer, time.Since(start), err)}
		if err != nil {
			return err
		}
		return c.Close()
	}
	var e error
	if s.Role == "front" {
		target, err := net.ResolveUDPAddr("udp", addr)
		if err != nil {
			return err
		}
		pc, err := net.ListenUDP("udp", &net.UDPAddr{IP: target.IP, Zone: target.Zone})
		if err != nil {
			return err
		}
		defer pc.Close()
		lifetime, stop := context.WithCancel(ctx)
		defer p.front.TrackProbe(lifetime, pc.LocalAddr())()
		defer stop()
		e = protocol.ProbeLocal(ctx, pc, target, s.ProbeName, h.Roots)
	} else {
		c, err := protocol.DialPeer(ctx, addr, s.ProbeName, h.Roots, nil)
		e = err
		if err == nil {
			e = c.CloseWithError(0, "health")
		}
	}
	if h.Port != 0 && (s.Role == "front" || s.Role == "tunnel") {
		if s.Role == "front" && s.Endpoint.Peer != "" {
			// Never label total front-to-exit latency as the front-to-relay RTT.
			if d := p.front.TunnelSince(start); d != nil {
				switch {
				case !d.Pending:
					p.links = []api.LinkSample{sampleLink(s.Endpoint.Peer, d.Duration, d.Err)}
				case errors.Is(ctx.Err(), context.DeadlineExceeded):
					// The local QUIC deadline may elapse before the TLS dial timeout.
					p.links = []api.LinkSample{sampleLink(s.Endpoint.Peer, time.Since(d.Start), ctx.Err())}
				}
			}
		} else {
			p.links = []api.LinkSample{sampleLink(s.ProbeName, time.Since(start), e)}
		}
	}
	return e
}

func sampleLink(peer string, d time.Duration, err error) api.LinkSample {
	return api.LinkSample{Peer: peer, MS: max(1, d.Milliseconds()), State: protocol.CheckError(err)}
}

type Supervisor struct {
	Host    *Host
	mu      sync.Mutex
	current *running
	last    api.Deployment
	failed  int64
}

func (s *Supervisor) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.current.close()
	s.current = nil
}
func (s *Supervisor) Stats() front.Stats {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.current == nil || s.current.front == nil {
		return front.Stats{}
	}
	return s.current.front.Stats()
}
func (s *Supervisor) check(ctx context.Context, p *running) error {
	if p.node != nil {
		deadline := time.NewTimer(3 * time.Second)
		defer deadline.Stop()
		for !p.node.Available() {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-p.done:
				return errors.New("exit stopped")
			case <-deadline.C:
				return errors.New("exit not ready")
			case <-time.After(20 * time.Millisecond):
			}
		}
	}
	return s.Host.probe(ctx, p)
}
