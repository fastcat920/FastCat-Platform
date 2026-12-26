package packet

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/netip"
	"testing"
	"time"

	"fastcat.local/platform/network/protocol"
	"golang.org/x/net/dns/dnsmessage"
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
)

type mockPipe struct{ net.Conn }

func (p mockPipe) CloseWrite() error { return nil }

func peer(t testing.TB, p *Stack) *stack.Stack {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	s := stack.New(stack.Options{NetworkProtocols: []stack.NetworkProtocolFactory{ipv4.NewProtocol, ipv6.NewProtocol}, TransportProtocols: []stack.TransportProtocolFactory{tcp.NewProtocol, udp.NewProtocol}})
	nic := channel.New(256, MTU, "")
	if e := s.CreateNIC(1, nic); e != nil {
		t.Fatal(e)
	}
	for _, ip := range []string{"100.69.0.1", "fd52:fc::1"} {
		addr := netip.MustParseAddr(ip)
		proto := ipv4.ProtocolNumber
		if addr.Is6() {
			proto = ipv6.ProtocolNumber
		}
		if e := s.AddProtocolAddress(1, tcpip.ProtocolAddress{Protocol: proto, AddressWithPrefix: tcpip.AddressWithPrefix{Address: tcpip.AddrFromSlice(addr.AsSlice()), PrefixLen: addr.BitLen()}}, stack.AddressProperties{}); e != nil {
			t.Fatal(e)
		}
	}
	s.SetRouteTable([]tcpip.Route{{Destination: header.IPv4EmptySubnet, NIC: 1}, {Destination: header.IPv6EmptySubnet, NIC: 1}})
	ch1, ch2 := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(ch1)
		for {
			pkt := nic.ReadContext(ctx)
			if pkt == nil {
				return
			}
			v := pkt.ToView()
			p.Write(v.AsSlice())
			v.Release()
			pkt.DecRef()
		}
	}()
	go func() {
		defer close(ch2)
		for {
			b := p.Read()
			if len(b) == 0 {
				return
			}
			proto := ipv4.ProtocolNumber
			if b[0]>>4 == 6 {
				proto = ipv6.ProtocolNumber
			}
			pkt := stack.NewPacketBuffer(stack.PacketBufferOptions{Payload: buffer.MakeWithData(b)})
			nic.InjectInbound(proto, pkt)
			pkt.DecRef()
		}
	}()
	t.Cleanup(func() {
		cancel()
		p.Close()
		<-ch1
		<-ch2
		nic.Close()
		s.Close()
		s.Wait()
	})
	return s
}
func full(addr netip.Addr, port uint16) tcpip.FullAddress {
	return tcpip.FullAddress{NIC: 1, Addr: tcpip.AddrFromSlice(addr.AsSlice()), Port: port}
}
func TestSystemPackets(t *testing.T) {
	destinations := make(chan string, 8)
	p, e := New(func(_ context.Context, n, h string) (Pipe, error) {
		destinations <- n + " " + h
		a, b := net.Pipe()
		go func() {
			defer b.Close()
			if n == "tcp" {
				io.Copy(b, b)
				return
			}
			buf := make([]byte, 65535)
			for {
				n, e := protocol.ReadPacket(b, buf)
				if e != nil || protocol.WritePacket(b, buf[:n]) != nil {
					return
				}
			}
		}()
		return mockPipe{a}, nil
	})
	if e != nil {
		t.Fatal(e)
	}
	s := peer(t, p)
	dns := full(resolver, 53)
	dc, e := gonet.DialUDP(s, nil, &dns, ipv4.ProtocolNumber)
	if e != nil {
		t.Fatal(e)
	}
	defer dc.Close()
	for _, v6 := range []bool{false, true} {
		typ, proto := dnsmessage.TypeA, ipv4.ProtocolNumber
		if v6 {
			typ, proto = dnsmessage.TypeAAAA, ipv6.ProtocolNumber
		}
		q := dnsmessage.Message{Header: dnsmessage.Header{ID: 42}, Questions: []dnsmessage.Question{{Name: dnsmessage.MustNewName("Stream.Example."), Type: typ, Class: dnsmessage.ClassINET}}}
		raw, _ := q.Pack()
		dc.SetDeadline(time.Now().Add(2 * time.Second))
		if _, e = dc.Write(raw); e != nil {
			t.Fatal(e)
		}
		b := make([]byte, 65535)
		n, e := dc.Read(b)
		if e != nil {
			t.Fatal(e)
		}
		if e = q.Unpack(b[:n]); e != nil || len(q.Answers) != 1 || q.ID != 42 {
			t.Fatal(e, q)
		}
		var ip netip.Addr
		if v6 {
			ip = netip.AddrFrom16(q.Answers[0].Body.(*dnsmessage.AAAAResource).AAAA)
		} else {
			ip = netip.AddrFrom4(q.Answers[0].Body.(*dnsmessage.AResource).A)
		}
		for _, network := range []string{"udp", "tcp"} {
			addr := full(ip, 443)
			var c net.Conn
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			if network == "udp" {
				c, e = gonet.DialUDP(s, nil, &addr, proto)
			} else {
				c, e = gonet.DialContextTCP(ctx, s, addr, proto)
			}
			cancel()
			if e != nil {
				t.Fatal(e)
			}
			c.SetDeadline(time.Now().Add(2 * time.Second))
			for _, size := range []int{1200, 77} {
				data := bytes.Repeat([]byte{0x5c}, size)
				if _, e = c.Write(data); e != nil {
					t.Fatal(e)
				}
				if _, e = io.ReadFull(c, b[:size]); e != nil || !bytes.Equal(b[:size], data) {
					t.Fatal(network, ip, e)
				}
			}
			c.Close()
			select {
			case dst := <-destinations:
				if dst != network+" stream.example:443" {
					t.Fatal(dst)
				}
			case <-time.After(time.Second):
				t.Fatal("no flow")
			}
			t.Logf("IPv%d %s preserved domain + 1200 and 77 bytes", map[bool]int{false: 4, true: 6}[v6], network)
		}
	}
	if p.Write([]byte{0x45}) || p.Write(make([]byte, MTU+1)) {
		t.Fatal("bad packet accepted")
	}
	for _, s := range []string{"198.18.0.9", "198.19.0.1", "fd52:fc:1::1:1"} {
		if h, ok := p.dns.host(netip.MustParseAddr(s)); ok {
			t.Fatal(fmt.Sprint("collision ", h))
		}
	}
}
func BenchmarkFcpLocalUDP(b *testing.B) {
	for _, sz := range []int{96, 1200} {
		b.Run(fmt.Sprint(sz), func(b *testing.B) {
			p, e := New(func(ctx context.Context, n, h string) (Pipe, error) {
				a, c := net.Pipe()
				go func() {
					defer c.Close()
					buf := make([]byte, 65535)
					for {
						n, e := protocol.ReadPacket(c, buf)
						if e != nil || protocol.WritePacket(c, buf[:n]) != nil {
							return
						}
					}
				}()
				return mockPipe{a}, nil
			})
			if e != nil {
				b.Fatal(e)
			}
			s := peer(b, p)
			addr := full(netip.MustParseAddr("192.0.2.1"), 443)
			conn, e := gonet.DialUDP(s, nil, &addr, ipv4.ProtocolNumber)
			if e != nil {
				b.Fatal(e)
			}
			defer conn.Close()
			conn.SetDeadline(time.Now().Add(20 * time.Second))
			data := bytes.Repeat([]byte{0x57}, sz)
			resp := make([]byte, sz+1)
			exchange := func() {
				if _, e := conn.Write(data); e != nil {
					b.Fatal(e)
				}
				if n, e := conn.Read(resp); e != nil || n != sz || !bytes.Equal(data, resp[:n]) {
					b.Fatal(n, e)
				}
			}
			exchange()
			b.SetBytes(int64(2 * sz))
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				exchange()
			}
			b.StopTimer()
		})
	}
}
