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
func (h *Host) policies(s Spec) (map[string]*policy.Engine, error) {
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
		engines[id] = engine
	}
	return engines, nil
}
func (h *Host) start(parent context.Context, s Spec) (*running, error) {
	if s.Role != h.Role || h.StateDir == "" {
		return nil, ErrConfig
	}
	engines, e := h.policies(s)
	if e != nil {
		return nil, e
	}
	ctx, cancel := context.WithCancel(parent)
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
		if s.Role == "tunnel" {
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
	go func() { defer close(p.done); p.err = fn() }()
	return p, nil
}

func (h *Host) probe(ctx context.Context, p *running) error {
	if !p.alive() {
		return errors.New("stopped")
	}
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
		group, probe := errgroup.WithContext(ctx)
		group.SetLimit(8)
		for _, link := range s.Outlets {
			group.Go(func() error { return h.peer(link.Peer).ProbeOutlet(probe, link.Address) })
		}
		if err := group.Wait(); err != nil {
			return policy.ErrOutlet
		}
	}
	c, e := protocol.DialPeer(ctx, addr, s.ProbeName, h.Roots, nil)
	if e != nil {
		return e
	}
	return c.CloseWithError(0, "health")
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
