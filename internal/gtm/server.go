// Package gtm serves one delegated zone from a local, read-only routing snapshot.
// It never resolves client-supplied names or opens an upstream connection.
package gtm

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/dns/dnsmessage"
	"golang.org/x/sync/errgroup"
	"golang.org/x/time/rate"
)

const TTL = 20

type Lookup func(name string, v6 bool, salt uint16) (ip netip.Addr, known, fresh bool)

type Server struct {
	zone      string
	ns        []dnsmessage.Name
	lookup    Lookup
	udp       *net.UDPConn
	tcp       *net.TCPListener
	limit     *rate.Limiter
	closeOnce sync.Once
}

// Listen binds both transports before advertising the zone. A zero port is
// useful in isolated tests. The name servers must be outside this delegation.
func Listen(address, zone string, ns []string, lookup Lookup) (*Server, error) {
	addr, err := netip.ParseAddrPort(address)
	if err != nil || addr.Addr().IsMulticast() || lookup == nil || len(ns) < 1 || len(ns) > 2 || len(zone) > 224 || zone == "" {
		return nil, errors.New("invalid GTM configuration")
	}
	s := &Server{zone: zone + ".", lookup: lookup, limit: rate.NewLimiter(2000, 4000)}
	for _, host := range ns {
		if host == zone || strings.HasSuffix(host, "."+zone) || len(host) > 200 || host == "" {
			return nil, errors.New("invalid external name server")
		}
		n, e := dnsmessage.NewName(host + ".")
		if e != nil {
			return nil, e
		}
		s.ns = append(s.ns, n)
	}
	s.tcp, err = net.ListenTCP("tcp", net.TCPAddrFromAddrPort(addr))
	if err != nil {
		return nil, err
	}
	s.udp, err = net.ListenUDP("udp", net.UDPAddrFromAddrPort(s.tcp.Addr().(*net.TCPAddr).AddrPort()))
	if err != nil {
		s.tcp.Close()
		return nil, err
	}
	return s, nil
}
func (s *Server) Addr() string { return s.tcp.Addr().String() }
func (s *Server) Close()       { s.closeOnce.Do(func() { s.tcp.Close(); s.udp.Close() }) }

func (s *Server) reply(raw []byte, tcp bool) []byte {
	var parser dnsmessage.Parser
	h, e := parser.Start(raw)
	if e != nil || h.Response || h.OpCode != 0 || h.Truncated || len(raw) > 4096 {
		return nil
	}
	q, e := parser.Question()
	if e != nil {
		return nil
	}
	if _, e = parser.Question(); e != dnsmessage.ErrSectionDone {
		return nil
	}
	name := strings.ToLower(q.Name.String())
	apex := name == s.zone
	m := dnsmessage.Message{Header: dnsmessage.Header{ID: h.ID, Response: true, RecursionDesired: h.RecursionDesired}, Questions: []dnsmessage.Question{q}}
	zone, _ := dnsmessage.NewName(s.zone)
	makeRR := func(owner dnsmessage.Name, typ dnsmessage.Type, body dnsmessage.ResourceBody) dnsmessage.Resource {
		return dnsmessage.Resource{Header: dnsmessage.ResourceHeader{Name: owner, Type: typ, Class: dnsmessage.ClassINET, TTL: TTL}, Body: body}
	}
	soa := func() dnsmessage.Resource {
		mailbox, _ := dnsmessage.NewName("hostmaster." + s.zone)
		return makeRR(zone, dnsmessage.TypeSOA, &dnsmessage.SOAResource{NS: s.ns[0], MBox: mailbox, Serial: uint32(time.Now().Unix() / TTL), Refresh: 60, Retry: 20, Expire: 600, MinTTL: TTL})
	}
	if q.Class != dnsmessage.ClassINET || (!apex && !strings.HasSuffix(name, "."+s.zone)) {
		m.RCode = dnsmessage.RCodeRefused
	} else {
		m.Authoritative = true
		switch {
		case apex && q.Type == dnsmessage.TypeNS:
			for _, n := range s.ns {
				m.Answers = append(m.Answers, makeRR(q.Name, q.Type, &dnsmessage.NSResource{NS: n}))
			}
		case apex && q.Type == dnsmessage.TypeSOA:
			m.Answers = []dnsmessage.Resource{soa()}
		case !apex:
			ip, known, fresh := s.lookup(strings.TrimSuffix(name, "."), q.Type == dnsmessage.TypeAAAA, h.ID)
			switch {
			case !fresh:
				m.RCode = dnsmessage.RCodeServerFailure
			case !known:
				m.RCode = dnsmessage.RCodeNameError
			case q.Type == dnsmessage.TypeA && ip.Is4():
				m.Answers = []dnsmessage.Resource{makeRR(q.Name, q.Type, &dnsmessage.AResource{A: ip.As4()})}
			case q.Type == dnsmessage.TypeAAAA && ip.Is6():
				m.Answers = []dnsmessage.Resource{makeRR(q.Name, q.Type, &dnsmessage.AAAAResource{AAAA: ip.As16()})}
			}
		}
		if len(m.Answers) == 0 && m.RCode != dnsmessage.RCodeServerFailure {
			m.Authorities = []dnsmessage.Resource{soa()}
		}
	}
	out, err := m.Pack()
	if err != nil {
		return nil
	}
	if !tcp && len(out) > 512 {
		m.Answers, m.Authorities = nil, nil
		m.Truncated = true
		out, _ = m.Pack()
	}
	return out
}

func (s *Server) Serve(ctx context.Context) error {
	g, ctx := errgroup.WithContext(ctx)
	stop := context.AfterFunc(ctx, s.Close)
	defer stop()
	defer s.Close()
	g.Go(func() error {
		buf := make([]byte, 4097)
		for {
			n, addr, err := s.udp.ReadFromUDPAddrPort(buf)
			if err != nil {
				if ctx.Err() != nil {
					return nil
				}
				return err
			}
			if !s.limit.Allow() {
				continue
			}
			if out := s.reply(buf[:n], false); len(out) > 0 {
				_, _ = s.udp.WriteToUDPAddrPort(out, addr)
			}
		}
	})
	g.Go(func() error {
		var wg sync.WaitGroup
		defer wg.Wait()
		slots := make(chan struct{}, 64)
		for {
			c, err := s.tcp.AcceptTCP()
			if err != nil {
				if ctx.Err() != nil {
					return nil
				}
				return err
			}
			select {
			case slots <- struct{}{}:
			default:
				c.Close()
				continue
			}
			wg.Go(func() {
				defer func() { <-slots }()
				defer c.Close()
				interrupt := context.AfterFunc(ctx, func() { c.Close() })
				defer interrupt()
				c.SetDeadline(time.Now().Add(5 * time.Second))
				var prefix [2]byte
				var buf [4096]byte
				for range 8 {
					if _, err := io.ReadFull(c, prefix[:]); err != nil {
						return
					}
					n := int(binary.BigEndian.Uint16(prefix[:]))
					if n > len(buf) || n < 12 || !s.limit.Allow() {
						return
					}
					if _, err := io.ReadFull(c, buf[:n]); err != nil {
						return
					}
					out := s.reply(buf[:n], true)
					if len(out) == 0 {
						return
					}
					binary.BigEndian.PutUint16(prefix[:], uint16(len(out)))
					if _, err := c.Write(prefix[:]); err != nil {
						return
					}
					if _, err := c.Write(out); err != nil {
						return
					}
				}
			})
		}
	})
	return g.Wait()
}
