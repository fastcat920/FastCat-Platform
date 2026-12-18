package transit

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"time"
)

type DialTarget func(context.Context, string, string) (net.Conn, error)

// OutletDial sends a single already-resolved IP target. Hostnames are not
// re-resolved at the next hop. A failed link never falls back to direct.
func (p Peer) OutletDial(addr string) DialTarget {
	return func(ctx context.Context, network, target string) (net.Conn, error) {
		if !numeric(target) || (network != "udp" && network != "tcp") || len(target) > 320 {
			return nil, ErrLink
		}
		c, e := p.Dial(ctx, Outlet, addr)
		if e != nil {
			return nil, e
		}
		success := false
		defer func() {
			if !success {
				c.Close()
			}
		}()
		stop := context.AfterFunc(ctx, func() { c.Close() })
		defer stop()
		_ = c.SetDeadline(time.Now().Add(6 * time.Second))
		header := append([]byte(network), binary.BigEndian.AppendUint16(nil, uint16(len(target)))...)
		if _, e = c.Write(append(header, target...)); e != nil {
			return nil, e
		}
		var ok [1]byte
		if _, e = io.ReadFull(c, ok[:]); e != nil || ok[0] != 1 {
			return nil, errors.New("outlet refused target")
		}
		_ = c.SetDeadline(time.Time{})
		success = true
		if network == "udp" {
			return PacketConn{c}, nil
		}
		return c, nil
	}
}
func numeric(target string) bool {
	h, _, e := net.SplitHostPort(target)
	return e == nil && net.ParseIP(h) != nil && fixedEndpoint(target) == nil
}
func (p Peer) ServeOutlet(ctx context.Context, l net.Listener, dial DialTarget) error {
	if dial == nil {
		l.Close()
		return ErrLink
	}
	return p.Serve(ctx, Outlet, l, func(ctx context.Context, c net.Conn) {
		_ = c.SetDeadline(time.Now().Add(7 * time.Second))
		var header [5]byte
		if _, e := io.ReadFull(c, header[:]); e != nil {
			return
		}
		n := int(binary.BigEndian.Uint16(header[3:]))
		network := string(header[:3])
		if network == "chk" && n == 0 {
			_, _ = c.Write([]byte{1})
			return
		}
		if n < 1 || n > 320 || (network != "tcp" && network != "udp") {
			return
		}
		b := make([]byte, n)
		if _, e := io.ReadFull(c, b); e != nil || !numeric(string(b)) {
			return
		}
		up, e := dial(ctx, network, string(b))
		if e != nil {
			_, _ = c.Write([]byte{0})
			return
		}
		defer up.Close()
		if _, e = c.Write([]byte{1}); e != nil {
			return
		}
		_ = c.SetDeadline(time.Time{})
		if network == "udp" {
			c = PacketConn{c}
		}
		Duplex(ctx, c, up, 90*time.Second, network == "udp")
	})
}

// ProbeOutlet verifies the complete mutual TLS exchange and acknowledgement
// from the matching peer without opening a connection to any destination.
func (p Peer) ProbeOutlet(ctx context.Context, addr string) error {
	c, e := p.Dial(ctx, Outlet, addr)
	if e != nil {
		return e
	}
	defer c.Close()
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	_ = c.SetDeadline(time.Now().Add(3 * time.Second))
	if _, e = c.Write([]byte{'c', 'h', 'k', 0, 0}); e != nil {
		return e
	}
	var ack [1]byte
	if _, e = io.ReadFull(c, ack[:]); e != nil || ack[0] != 1 {
		return ErrLink
	}
	return nil
}
