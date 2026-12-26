package packet

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/netip"
	"slices"
	"testing"
	"time"

	"fastcat.local/platform/network/protocol"
	"gvisor.dev/gvisor/pkg/tcpip/adapters/gonet"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv4"
)

// One request in flight. Measures local stack round-trip cost, not WAN capacity.
func echoConn(t testing.TB, network string) net.Conn {
	t.Helper()
	p, err := New(func(_ context.Context, n, _ string) (Pipe, error) {
		a, c := net.Pipe()
		go func() {
			defer c.Close()
			if n == "tcp" {
				_, _ = io.Copy(c, c)
				return
			}
			buf := make([]byte, 65535)
			for {
				n, err := protocol.ReadPacket(c, buf)
				if err != nil || protocol.WritePacket(c, buf[:n]) != nil {
					return
				}
			}
		}()
		return mockPipe{a}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	s := peer(t, p)
	addr := full(netip.MustParseAddr("192.0.2.1"), 443)
	var c net.Conn
	if network == "udp" {
		c, err = gonet.DialUDP(s, nil, &addr, ipv4.ProtocolNumber)
	} else {
		c, err = gonet.DialContextTCP(t.Context(), s, addr, ipv4.ProtocolNumber)
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}
func BenchmarkFcpEcho(b *testing.B) {
	for _, network := range []string{"tcp", "udp"} {
		b.Run(network, func(b *testing.B) {
			c := echoConn(b, network)
			if err := c.SetDeadline(time.Now().Add(time.Minute)); err != nil {
				b.Fatal(err)
			}
			size := 1200
			if network == "tcp" {
				size = 16384
			}
			src := bytes.Repeat([]byte{0x36}, size)
			dst := make([]byte, size)
			var samples [4096]time.Duration
			b.SetBytes(int64(size * 2))
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				start := time.Now()
				if n, err := c.Write(src); err != nil || n != size {
					b.Fatal(n, err)
				}
				if _, err := io.ReadFull(c, dst); err != nil || !bytes.Equal(src, dst) {
					b.Fatal("echo", err)
				}
				samples[i%len(samples)] = time.Since(start)
			}
			b.StopTimer()
			window := samples[:min(b.N, len(samples))]
			slices.Sort(window)
			b.ReportMetric(float64(window[(len(window)-1)*95/100]), "p95-ns")
			b.ReportMetric(float64(window[(len(window)-1)*99/100]), "p99-ns")
		})
	}
}
