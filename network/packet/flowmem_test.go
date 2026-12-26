package packet

import (
	"context"
	"gvisor.dev/gvisor/pkg/tcpip/adapters/gonet"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv4"
	"io"
	"net"
	"net/netip"
	"runtime"
	"testing"
	"time"
)

func TestFcpUDPLiveHeap(t *testing.T) {
	collect := func() int64 {
		runtime.GC()
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return int64(m.HeapAlloc)
	}
	done := make(chan bool, 128)
	p, e := New(func(ctx context.Context, n, h string) (Pipe, error) {
		a, c := net.Pipe()
		go func() {
			defer c.Close()
			var frame [66]byte
			if _, err := io.ReadFull(c, frame[:]); err == nil {
				done <- true
			}
			var more [1]byte
			c.Read(more[:])
		}()
		return mockPipe{a}, nil
	})
	if e != nil {
		t.Fatal(e)
	}
	s := peer(t, p)
	addr := full(netip.MustParseAddr("192.0.2.1"), 443)
	base := collect()
	for i := range 100 {
		conn, e := gonet.DialUDP(s, nil, &addr, ipv4.ProtocolNumber)
		if e != nil {
			t.Fatal(e)
		}
		defer conn.Close()
		if _, e := conn.Write(make([]byte, 64)); e != nil {
			t.Fatal(e)
		}
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal(i)
		}
	}
	time.Sleep(60 * time.Millisecond)
	after := collect()
	t.Logf("Go heap delta with 100 live UDP flows including simulated peer and pipe: %.2f MiB", float64(after-base)/(1<<20))
}
