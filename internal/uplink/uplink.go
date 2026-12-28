// Package uplink pins only FastCat transport, control and rule-direct
// sockets to the original route while a full desktop TUN is in use.
package uplink

import (
	"context"
	"net"
	"sync/atomic"
	"syscall"
	"time"
)

type binding struct {
	v4, v6 int
	dns    string
}

var active atomic.Pointer[binding]

func Acquire() (func(), error) {
	b, e := capture()
	if e != nil {
		return nil, e
	}
	if !active.CompareAndSwap(nil, b) {
		return nil, net.ErrClosed
	}
	return func() { active.CompareAndSwap(b, nil) }, nil
}
func (b *binding) control(network, address string, c syscall.RawConn) error {
	if ip, _, _ := net.SplitHostPort(address); net.ParseIP(ip).IsLoopback() {
		return nil
	}
	index := b.v4
	v6 := network == "tcp6" || network == "udp6"
	if v6 {
		index = b.v6
	}
	if index == 0 {
		return net.ErrClosed
	}
	var err error
	if e := c.Control(func(fd uintptr) { err = bind(fd, index, v6) }); e != nil {
		return e
	}
	return err
}
func (b *binding) resolver() *net.Resolver {
	if b == nil {
		return net.DefaultResolver
	}
	return &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
		if b.dns != "" {
			address = b.dns
		}
		d := net.Dialer{Control: b.control, Timeout: 4 * time.Second}
		return d.DialContext(ctx, network, address)
	}}
}
func Resolver() *net.Resolver { return active.Load().resolver() }
func Dialer(timeout time.Duration) net.Dialer {
	d := net.Dialer{Timeout: timeout, KeepAlive: 30 * time.Second}
	if b := active.Load(); b != nil {
		d.Control = b.control
		d.Resolver = b.resolver()
	}
	return d
}
func Dial(ctx context.Context, network, address string) (net.Conn, error) {
	d := Dialer(30 * time.Second)
	return d.DialContext(ctx, network, address)
}
func Packet(ctx context.Context, v6 bool) (net.PacketConn, error) {
	b := active.Load()
	if b == nil {
		return nil, nil
	}
	lc := net.ListenConfig{Control: b.control}
	if v6 {
		return lc.ListenPacket(ctx, "udp6", "[::]:0")
	}
	return lc.ListenPacket(ctx, "udp4", "0.0.0.0:0")
}
