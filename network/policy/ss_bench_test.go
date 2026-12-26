package policy

import (
	"bytes"
	"github.com/shadowsocks/go-shadowsocks2/socks"
	"io"
	"net"
	"sync"
	"testing"
)

type echoPacket struct {
	net.PacketConn
	wire []byte
}

func (e *echoPacket) ReadFrom(b []byte) (int, net.Addr, error) { return copy(b, e.wire), nil, nil }
func BenchmarkSSRead(b *testing.B) {
	addr := socks.ParseAddr("203.0.113.7:443")
	mock := &echoPacket{wire: append(append([]byte{}, addr...), make([]byte, 1200)...)}
	c := ssUDP{packets: mock, dest: addr}
	buf := make([]byte, 65535)
	b.ReportAllocs()
	for b.Loop() {
		n, e := c.Read(buf)
		if n != 1200 || e != nil {
			b.Fatal(n, e)
		}
	}
}

type ssTestConn struct{ net.Conn }

func (ssTestConn) RemoteAddr() net.Addr { return nil }

func (e *echoPacket) WriteTo(b []byte, _ net.Addr) (int, error) {
	if !bytes.Equal(e.wire, b) {
		return 0, ErrOutlet
	}
	return len(b), nil
}

func TestSSPacketBuffers(t *testing.T) {
	var wg sync.WaitGroup
	for _, target := range []string{"203.0.113.7:443", "[2001:db8::1]:53", "demo.invalid:8080"} {
		addr := socks.ParseAddr(target)
		for _, size := range []int{0, 1200, ssSmallFrame - len(addr), ssSmallFrame - len(addr) + 1, 65000} {
			payload := bytes.Repeat([]byte{byte(size)}, size)
			mock := &echoPacket{wire: append(append([]byte{}, addr...), payload...)}
			c := &ssUDP{Conn: ssTestConn{}, packets: mock, dest: addr}
			for range 2 {
				wg.Go(func() {
					buf := make([]byte, size+1)
					for range 10 {
						if n, err := c.Write(payload); err != nil || n != size {
							t.Errorf("write %s %d: %d %v", target, size, n, err)
							return
						}
						if n, err := c.Read(buf); err != nil || n != size || !bytes.Equal(buf[:n], payload) {
							t.Errorf("read %s %d: %d %v", target, size, n, err)
							return
						}
					}
				})
			}
		}
	}
	wg.Wait()
}
func TestSSPacketValidation(t *testing.T) {
	addr := socks.ParseAddr("203.0.113.7:443")
	mock := &echoPacket{}
	c := ssUDP{Conn: ssTestConn{}, packets: mock, dest: addr}
	if n, err := c.Write(make([]byte, 65001)); n != 0 || err != io.ErrShortBuffer {
		t.Fatal(n, err)
	}
	b := make([]byte, 2)
	for _, bad := range [][]byte{nil, {socks.AtypIPv6, 1}, socks.ParseAddr("203.0.113.7:444"), socks.ParseAddr("203.0.113.8:443")} {
		mock.wire = bad
		if n, err := c.Read(b); n != 0 || err != ErrOutlet {
			t.Fatal(n, err)
		}
	}
	host := "203.0.113.7"
	mock.wire = append(append([]byte{socks.AtypDomainName, byte(len(host))}, host...), 1, 187, 4, 5, 6)
	if n, err := c.Read(b); err != nil || n != 2 || !bytes.Equal(b, []byte{4, 5}) {
		t.Fatal(n, err, b)
	}
}

func BenchmarkSSWrite(b *testing.B) {
	addr := socks.ParseAddr("203.0.113.7:443")
	data := make([]byte, 1200)
	mock := &echoPacket{wire: append(append([]byte{}, addr...), data...)}
	c := ssUDP{Conn: ssTestConn{}, packets: mock, dest: addr}
	b.ReportAllocs()
	for b.Loop() {
		if n, err := c.Write(data); n != len(data) || err != nil {
			b.Fatal(n, err)
		}
	}
}
