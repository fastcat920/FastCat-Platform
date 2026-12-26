package service

import (
	"context"
	"fastcat.local/platform/network/front"
	"io"
	"net"
	"testing"
	"time"
)

func TestForwardData(t *testing.T) {
	for _, proto := range []string{"tcp", "udp"} {
		t.Run(proto, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var addr string
			done := make(chan struct{})
			if proto == "tcp" {
				target, e := net.Listen("tcp", "127.0.0.1:0")
				if e != nil {
					t.Fatal(e)
				}
				defer target.Close()
				go func() {
					c, e := target.Accept()
					if e == nil {
						defer c.Close()
						io.Copy(c, c)
					}
				}()
				ln, e := net.Listen("tcp", "127.0.0.1:0")
				if e != nil {
					t.Fatal(e)
				}
				addr = ln.Addr().String()
				go func() { defer close(done); serveStreams(ctx, ln, target.Addr().String()) }()
			} else {
				target, e := net.ListenPacket("udp", "127.0.0.1:0")
				if e != nil {
					t.Fatal(e)
				}
				defer target.Close()
				go func() {
					b := make([]byte, 64)
					n, a, e := target.ReadFrom(b)
					if e == nil {
						target.WriteTo(b[:n], a)
					}
				}()
				ln, e := net.ListenPacket("udp", "127.0.0.1:0")
				if e != nil {
					t.Fatal(e)
				}
				addr = ln.LocalAddr().String()
				go func() {
					defer close(done)
					(&front.Forwarder{PlainUDP: true, Target: target.LocalAddr().String()}).Run(ctx, ln)
				}()
			}
			c, e := net.DialTimeout(proto, addr, time.Second)
			if e != nil {
				t.Fatal(e)
			}
			defer c.Close()
			c.SetDeadline(time.Now().Add(2 * time.Second))
			if _, e = c.Write([]byte("ping")); e != nil {
				t.Fatal(e)
			}
			b := make([]byte, 4)
			if _, e = io.ReadFull(c, b); e != nil || string(b) != "ping" {
				t.Fatalf("echo %q %v", b, e)
			}
			cancel()
			select {
			case <-done:
			case <-time.After(time.Second):
				t.Fatal("listener did not close")
			}
		})
	}
}

func TestForwardBurst(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:0", "[::1]:0"} {
		target, e := net.ListenPacket("udp", addr)
		if e != nil {
			if addr[0] == '[' {
				continue
			}
			t.Fatal(e)
		}
		defer target.Close()
		ln, e := net.ListenPacket("udp", addr)
		if e != nil {
			t.Fatal(e)
		}
		c, e := net.Dial("udp", ln.LocalAddr().String())
		if e != nil {
			t.Fatal(e)
		}
		defer c.Close()
		for i := range 16 {
			b := make([]byte, 1100+i*100)
			b[0] = byte(i)
			if _, e := c.Write(b); e != nil {
				t.Fatal(e)
			}
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		f := &front.Forwarder{PlainUDP: true, Target: target.LocalAddr().String()}
		done := make(chan error, 1)
		go func() { done <- f.Run(ctx, ln) }()
		target.SetReadDeadline(time.Now().Add(2 * time.Second))
		buf := make([]byte, 4096)
		for i := range 16 {
			n, _, err := target.ReadFrom(buf)
			if err != nil || n != 1100+i*100 || buf[0] != byte(i) {
				t.Fatalf("packet %d got %d: %v stats=%+v", i, n, err, f.Stats())
			}
		}
		cancel()
		if e := <-done; e != nil {
			t.Fatal(e)
		}
	}
}
