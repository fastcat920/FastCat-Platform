// Package transit provides authenticated point-to-point FastCat links.
// The server binds an identity to one role. The forwarder cannot specify
// a destination on a tunnel link. Only an exit can initiate an outlet link.
package transit

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fastcat.local/platform/network/protocol"
	"fmt"
	"io"
	"net"
	"sync"
	"time"
)

const (
	Tunnel = "fcp-tunnel/1"
	Outlet = "fcp-outlet/1"
)

var ErrLink = errors.New("transit: invalid peer or role")

type Peer struct {
	Cert  tls.Certificate
	Roots *x509.CertPool
	Name  string
}

func (p Peer) config(role string, server bool) (*tls.Config, error) {
	if p.Name == "" || p.Roots == nil || len(p.Cert.Certificate) == 0 || p.Cert.PrivateKey == nil || (role != Tunnel && role != Outlet) {
		return nil, ErrLink
	}
	c := &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{p.Cert}, NextProtos: []string{role},
		SessionTicketsDisabled: true, VerifyConnection: func(state tls.ConnectionState) error {
			if state.NegotiatedProtocol != role || len(state.VerifiedChains) == 0 || len(state.PeerCertificates) == 0 {
				return ErrLink
			}
			return state.PeerCertificates[0].VerifyHostname(p.Name)
		}}
	if server {
		c.ClientAuth = tls.RequireAndVerifyClientCert
		c.ClientCAs = p.Roots
	} else {
		c.ServerName = p.Name
		c.RootCAs = p.Roots
	}
	return c, nil
}
func (p Peer) Dial(ctx context.Context, role, addr string) (net.Conn, error) {
	cfg, e := p.config(role, false)
	if e != nil {
		return nil, e
	}
	d := tls.Dialer{NetDialer: &net.Dialer{Timeout: 5 * time.Second}, Config: cfg}
	return d.DialContext(ctx, "tcp", addr)
}

// Serve accepts only connections with a mutually trusted certificate and
// explicitly matching DNS identity. Cancellation drains every active handler.
func (p Peer) Serve(ctx context.Context, role string, ln net.Listener, handler func(context.Context, net.Conn)) error {
	defer ln.Close()
	cfg, e := p.config(role, true)
	if e != nil {
		return e
	}
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(ctx, func() { ln.Close() })
	defer stop()
	var wg sync.WaitGroup
	defer wg.Wait()
	defer cancel()
	slots := make(chan struct{}, 512)
	for {
		raw, e := ln.Accept()
		if e != nil {
			if ctx.Err() != nil {
				return nil
			}
			return e
		}
		select {
		case slots <- struct{}{}:
		default:
			raw.Close()
			continue
		}
		wg.Go(func() {
			defer func() { <-slots }()
			defer raw.Close()
			stop := context.AfterFunc(ctx, func() { raw.Close() })
			defer stop()
			c := tls.Server(raw, cfg)
			handshake, finish := context.WithTimeout(ctx, 5*time.Second)
			e := c.HandshakeContext(handshake)
			finish()
			if e != nil {
				return
			}
			defer c.Close()
			handler(ctx, c)
		})
	}
}

// PacketConn preserves packet boundaries on a TLS stream. Exactly one reader
// and one writer are allowed concurrently.
type PacketConn struct{ net.Conn }

func (c PacketConn) Read(b []byte) (int, error) { return protocol.ReadPacket(c.Conn, b) }
func (c PacketConn) Write(b []byte) (int, error) {
	if e := protocol.WritePacket(c.Conn, b); e != nil {
		return 0, e
	}
	return len(b), nil
}
func (c PacketConn) CloseWrite() error {
	if w, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return w.CloseWrite()
	}
	return nil
}

// Duplex joins two stream or two packet endpoints with bounded idle time.
// The first half-close permits a final reply from the remote peer.
func Duplex(ctx context.Context, left, right net.Conn, idle time.Duration, packets bool) {
	child, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(child, func() { left.Close(); right.Close() })
	defer stop()
	defer cancel()
	defer left.Close()
	defer right.Close()
	finished := make(chan error, 2)
	cp := func(dst, src net.Conn) {
		reader := NewReader(src, packets)
		defer reader.Release()
		for {
			src.SetReadDeadline(time.Now().Add(idle))
			b, err := reader.Read()
			n := len(b)
			if n > 0 {
				dst.SetWriteDeadline(time.Now().Add(10 * time.Second))
				m, e := dst.Write(b[:n])
				if e != nil || n != m {
					finished <- io.ErrShortWrite
					return
				}
			}
			if err != nil {
				if !packets && errors.Is(err, io.EOF) {
					if w, ok := dst.(interface{ CloseWrite() error }); ok {
						_ = w.CloseWrite()
					}
				}
				finished <- err
				return
			}
		}
	}
	go cp(left, right)
	go cp(right, left)
	err := <-finished
	if packets || !errors.Is(err, io.EOF) {
		cancel()
	} else {
		t := time.NewTimer(min(idle, 10*time.Second))
		defer t.Stop()
		select {
		case <-finished:
			return
		case <-child.Done():
		case <-t.C:
			cancel()
		}
	}
	<-finished
}
func fixedEndpoint(addr string) error {
	h, p, e := net.SplitHostPort(addr)
	if e != nil || h == "" || p == "" || p == "0" {
		return fmt.Errorf("invalid fixed endpoint")
	}
	return nil
}

// ServeTunnel maps one incoming TLS connection to one UDP socket. The target
// is chosen by the receiving operator, never by a packet or remote client.
func (p Peer) ServeTunnel(ctx context.Context, l net.Listener, target string) error {
	if e := fixedEndpoint(target); e != nil {
		l.Close()
		return e
	}
	return p.Serve(ctx, Tunnel, l, func(ctx context.Context, c net.Conn) {
		u, e := (&net.Dialer{Timeout: 4 * time.Second}).DialContext(ctx, "udp", target)
		if e != nil {
			return
		}
		Duplex(ctx, PacketConn{c}, u, 90*time.Second, true)
	})
}

// ServeRelay authenticates both adjacent services. Keep packet framing so
// intermediate hops never accept a target address from the wire.
func (p Peer) ServeRelay(ctx context.Context, l net.Listener, target string, next Peer) error {
	if fixedEndpoint(target) != nil || next.Name == p.Name {
		l.Close()
		return ErrLink
	}
	if _, err := next.config(Tunnel, false); err != nil {
		l.Close()
		return err
	}
	return p.Serve(ctx, Tunnel, l, func(ctx context.Context, c net.Conn) {
		upstream, err := next.Dial(ctx, Tunnel, target)
		if err != nil {
			return
		}
		Duplex(ctx, PacketConn{c}, PacketConn{upstream}, 90*time.Second, true)
	})
}
