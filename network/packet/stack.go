package packet

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"strconv"
	"sync"
	"time"

	"fastcat.local/platform/network/protocol"
	"fastcat.local/platform/network/transit"
	"gvisor.dev/gvisor/pkg/buffer"
	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/adapters/gonet"
	"gvisor.dev/gvisor/pkg/tcpip/header"
	"gvisor.dev/gvisor/pkg/tcpip/link/channel"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv4"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv6"
	"gvisor.dev/gvisor/pkg/tcpip/stack"
	"gvisor.dev/gvisor/pkg/tcpip/transport/tcp"
	"gvisor.dev/gvisor/pkg/tcpip/transport/udp"
	"gvisor.dev/gvisor/pkg/waiter"
)

type Pipe interface {
	io.Reader
	io.Writer
	CloseWrite() error
	Close() error
	SetDeadline(time.Time) error
}
type Stream struct{ *protocol.TrackedStream }

func (s Stream) CloseWrite() error { return s.TrackedStream.Close() }
func (s Stream) Close() error      { s.CancelRead(0); return s.TrackedStream.Close() }

type Dial func(context.Context, string, string) (Pipe, error)

const MTU = 1400

type Stack struct {
	ctx    context.Context
	cancel context.CancelFunc
	nic    *channel.Endpoint
	ip     *stack.Stack
	dial   Dial
	dns    nameTable
	slots  chan struct{}
	stop   sync.Once
	gate   sync.Mutex
	wg     sync.WaitGroup
}

func New(d Dial) (*Stack, error) { return NewWithDNS(d, false) }
func NewWithDNS(d Dial, noAAAA bool) (*Stack, error) {
	if d == nil {
		return nil, errors.New("missing packet transport")
	}
	ctx, cancel := context.WithCancel(context.Background())
	p := &Stack{ctx: ctx, cancel: cancel, dial: d, nic: channel.New(256, MTU, ""), slots: make(chan struct{}, 512)}
	p.ip = stack.New(stack.Options{NetworkProtocols: []stack.NetworkProtocolFactory{ipv4.NewProtocol, ipv6.NewProtocol}, TransportProtocols: []stack.TransportProtocolFactory{tcp.NewProtocol, udp.NewProtocol}})
	for _, op := range []func() tcpip.Error{func() tcpip.Error { return p.ip.CreateNIC(1, p.nic) }, func() tcpip.Error { return p.ip.SetPromiscuousMode(1, true) }, func() tcpip.Error { return p.ip.SetSpoofing(1, true) }} {
		if e := op(); e != nil {
			p.Close()
			return nil, fmt.Errorf("VPN stack: %s", e)
		}
	}
	p.ip.SetRouteTable([]tcpip.Route{{Destination: header.IPv4EmptySubnet, NIC: 1}, {Destination: header.IPv6EmptySubnet, NIC: 1}})
	f := tcp.NewForwarder(p.ip, 0, 256, func(r *tcp.ForwarderRequest) {
		if !p.reserve() {
			r.Complete(true)
			return
		}
		defer p.release()
		var w waiter.Queue
		id := r.ID()
		ep, e := r.CreateEndpoint(&w)
		r.Complete(e != nil)
		if e == nil {
			p.bridge("tcp", id, gonet.NewTCPConn(&w, ep))
		}
	})
	p.ip.SetTransportProtocolHandler(tcp.ProtocolNumber, f.HandlePacket)
	// Use a scoped packet reference so rejecting a flow never leaks a clone.
	p.ip.SetTransportProtocolHandler(udp.ProtocolNumber, func(id stack.TransportEndpointID, b *stack.PacketBuffer) bool {
		if !p.reserve() {
			return true
		}
		var w waiter.Queue
		ep, e := udp.NewForwarderRequest(p.ip, id, b).CreateEndpoint(&w)
		if e != nil {
			p.release()
			return false
		}
		go func() { defer p.release(); p.bridge("udp", id, localDatagram{gonet.NewUDPConn(&w, ep), ep, &w}) }()
		return true
	})
	p.dns.noAAAA = noAAAA
	return p, nil
}

func (p *Stack) reserve() bool {
	p.gate.Lock()
	defer p.gate.Unlock()
	if p.ctx.Err() != nil {
		return false
	}
	select {
	case p.slots <- struct{}{}:
		p.wg.Add(1)
		return true
	default:
		return false
	}
}
func (p *Stack) release() { <-p.slots; p.wg.Done() }
func (p *Stack) Close() {
	p.stop.Do(func() {
		p.gate.Lock()
		p.cancel()
		p.gate.Unlock()
		p.ip.Close()
		p.nic.Close()
		p.ip.Wait()
		p.wg.Wait()
	})
}
func (p *Stack) Write(b []byte) bool {
	if p.ctx.Err() != nil || len(b) < 20 || len(b) > MTU {
		return false
	}
	var proto tcpip.NetworkProtocolNumber
	switch b[0] >> 4 {
	case 4:
		proto = ipv4.ProtocolNumber
	case 6:
		if len(b) < 40 {
			return false
		}
		proto = ipv6.ProtocolNumber
	default:
		return false
	}
	pkt := stack.NewPacketBuffer(stack.PacketBufferOptions{Payload: buffer.MakeWithData(b)})
	defer pkt.DecRef()
	p.nic.InjectInbound(proto, pkt)
	return true
}

// Read blocks until a response is ready or the session is closed.
func (p *Stack) Read() []byte {
	pkt := p.nextPacket(true)
	if pkt == nil {
		return nil
	}
	defer pkt.DecRef()
	dst := make([]byte, pkt.Size())
	copyPacketViews(dst, pkt)
	return dst
}

// Drain already queued bursts without registering a blocking select for
// each packet. Check cancellation before taking the fast path.
func (p *Stack) nextPacket(wait bool) *stack.PacketBuffer {
	if p.ctx.Err() != nil {
		return nil
	}
	if pkt := p.nic.Read(); pkt != nil || !wait {
		return pkt
	}
	return p.nic.ReadContext(p.ctx)
}

// ReadInto copies directly from the packet views into caller-owned storage.
func (p *Stack) ReadInto(dst []byte, wait bool) int {
	pkt := p.nextPacket(wait)
	if pkt == nil {
		return 0
	}
	defer pkt.DecRef()
	if pkt.Size() > len(dst) {
		return 0
	}
	return copyPacketViews(dst, pkt)
}

// dst must fit pkt.Size(). The reserved prefix is not part of the packet.
// Borrow the views only while the caller holds its packet reference.
func copyPacketViews(dst []byte, pkt *stack.PacketBuffer) int {
	views, skip := pkt.AsViewList()
	n := 0
	for v := views.Front(); v != nil; v = v.Next() {
		part := v.AsSlice()
		if skip >= len(part) {
			skip -= len(part)
			continue
		}
		n += copy(dst[n:], part[skip:])
		skip = 0
	}
	return n
}

func (p *Stack) bridge(network string, id stack.TransportEndpointID, conn net.Conn) {
	defer conn.Close()
	end := context.AfterFunc(p.ctx, func() { conn.Close() })
	defer end()
	ip, valid := netip.AddrFromSlice(id.LocalAddress.AsSlice())
	if !valid || id.LocalPort == 0 {
		return
	}
	if ip == resolver && id.LocalPort == 53 {
		p.resolve(conn, network)
		return
	}
	host, ok := p.dns.host(ip)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(p.ctx, 12*time.Second)
	ctx = p.dns.real.Load().annotate(ctx, ip)
	remote, e := p.dial(ctx, network, net.JoinHostPort(host, strconv.Itoa(int(id.LocalPort))))
	cancel()
	if e != nil {
		return
	}
	defer remote.Close()
	closeRemote := context.AfterFunc(p.ctx, func() { remote.Close() })
	defer closeRemote()
	if network == "udp" {
		datagrams(conn, remote)
		return
	}
	// Preserve half-close so a response after the request FIN can still arrive.
	done := make(chan struct{})
	go func() {
		defer close(done)
		if _, e := copyStream(remote, conn); e != nil {
			remote.Close()
		} else {
			remote.CloseWrite()
		}
	}()
	_, _ = copyStream(conn, remote)
	if c, ok := conn.(interface{ CloseWrite() error }); ok {
		c.CloseWrite()
	}
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	_ = remote.SetDeadline(time.Now().Add(5 * time.Second))
	<-done
}
func (p *Stack) resolve(c net.Conn, network string) {
	b := make([]byte, 4096)
	for {
		_ = c.SetDeadline(time.Now().Add(15 * time.Second))
		var n int
		var e error
		if network == "tcp" {
			n, e = protocol.ReadPacket(c, b)
		} else {
			n, e = c.Read(b)
		}
		if e != nil {
			return
		}
		out, e := p.dns.answerContext(p.ctx, b[:n])
		if e != nil {
			return
		}
		if network == "tcp" {
			e = protocol.WritePacket(c, out)
		} else {
			_, e = c.Write(out)
		}
		if e != nil {
			return
		}
	}
}

// DirectUDP is a connected datagram socket, not a framed tunnel stream.
type DirectUDP struct{ *net.UDPConn }

func (d DirectUDP) DatagramSocket() *net.UDPConn { return d.UDPConn }
func (DirectUDP) DirectDatagram()                {}
func (d DirectUDP) CloseWrite() error            { return d.Close() }
func datagrams(c net.Conn, r Pipe) {
	_, direct := r.(interface{ DirectDatagram() })
	// One idle clock per bidirectional flow. Only touch transport deadlines
	// on expiry, so both blocked reads and blocked writes still unblock.
	idle := newFlowIdle(60*time.Second, func() {
		now := time.Now()
		_ = c.SetDeadline(now)
		_ = r.SetDeadline(now)
	})
	defer idle.stop()
	done := make(chan struct{})
	stop := make(chan struct{})
	go func() {
		defer close(done)
		defer r.Close()
		send := func(b []byte) bool {
			if !idle.touch() {
				return false
			}
			if direct {
				_, err := r.Write(b)
				return err == nil
			}
			return protocol.WritePacket(r, b) == nil
		}
		if local, ok := c.(localDatagram); ok {
			local.pump(stop, send)
			return
		}
		b := make([]byte, 65535)
		for {
			n, e := c.Read(b)
			if e != nil || (n > 0 && !send(b[:n])) {
				return
			}
		}
	}()
	var socket transit.Reader
	var frames protocol.FrameLease
	defer frames.Release()
	var scratch []byte
	if d, ok := r.(interface{ DatagramSocket() *net.UDPConn }); ok && direct {
		socket = transit.NewReader(d.DatagramSocket(), true)
		defer socket.Release()
	} else if direct {
		scratch = make([]byte, 65535)
	} else {
		scratch = make([]byte, 1536)
	}
	for {
		var b []byte
		var e error
		if scratch == nil {
			b, e = socket.Read()
		} else if direct {
			var n int
			n, e = r.Read(scratch)
			if e == nil {
				b = scratch[:n]
			}
		} else {
			b, e = frames.Read(r, scratch)
		}
		if e != nil {
			break
		}
		if !idle.touch() {
			break
		}
		if _, e = c.Write(b); e != nil {
			break
		}
	}
	close(stop)
	c.Close()
	r.Close()
	<-done
}

// SetNoAAAA affects future DNS answers without invalidating active address maps.
func (p *Stack) SetNoAAAA(disabled bool) {
	p.dns.mu.Lock()
	p.dns.noAAAA = disabled
	p.dns.mu.Unlock()
}
