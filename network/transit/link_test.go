package transit

import (
	"bytes"
	"context"
	"fastcat.local/platform/internal/testenv"
	"io"
	"net"
	"testing"
	"time"
)

func TestOutlet(t *testing.T) {
	a, ar, e := testenv.Identity("a.invalid")
	if e != nil {
		t.Fatal(e)
	}
	b, br, e := testenv.Identity("b.invalid")
	if e != nil {
		t.Fatal(e)
	}
	ln, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	server, client := Peer{a, br, "b.invalid"}, Peer{b, ar, "a.invalid"}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- server.ServeOutlet(ctx, ln, func(_ context.Context, network, target string) (net.Conn, error) {
			if target != "192.0.2.10:80" {
				return nil, ErrLink
			}
			a, b := net.Pipe()
			go func() { defer b.Close(); _, _ = io.Copy(b, b) }()
			return a, nil
		})
	}()
	for _, proto := range []string{"tcp", "udp"} {
		c, e := client.OutletDial(ln.Addr().String())(ctx, proto, "192.0.2.10:80")
		if e != nil {
			t.Fatal(e)
		}
		_ = c.SetDeadline(time.Now().Add(2 * time.Second))
		if _, e = c.Write([]byte("test")); e != nil {
			t.Fatal(e)
		}
		var got [4]byte
		if _, e = io.ReadFull(c, got[:]); e != nil || string(got[:]) != "test" {
			t.Fatal(e)
		}
		c.Close()
	}
	if c, e := client.Dial(ctx, Tunnel, ln.Addr().String()); e == nil {
		c.Close()
		t.Fatal("wrong ALPN accepted")
	}
	for _, other := range []Peer{{b, ar, "wrong.invalid"}, {a, ar, "a.invalid"}, client} {
		target := "192.0.2.10:80"
		if other.Name == client.Name && other.Cert.Leaf == client.Cert.Leaf {
			target = "192.0.2.10:81"
		}
		if c, e := other.OutletDial(ln.Addr().String())(ctx, "tcp", target); e == nil {
			c.Close()
			t.Fatal("untrusted connection")
		}
	}
	cancel()
	select {
	case e := <-done:
		if e != nil {
			t.Fatal(e)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("shutdown blocked")
	}
}

func TestFramedReaderBoundaries(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	a.SetDeadline(time.Now().Add(3 * time.Second))
	r := NewReader(PacketConn{a}, true)
	defer r.Release()
	for _, size := range []int{1, 1536, 1537, 65507, 128} {
		want := bytes.Repeat([]byte{byte(size)}, size)
		done := make(chan error, 1)
		go func() { _, err := (PacketConn{b}).Write(want); done <- err }()
		got, err := r.Read()
		if err != nil || !bytes.Equal(got, want) {
			t.Fatal(size, err)
		}
		if err = <-done; err != nil {
			t.Fatal(err)
		}
	}
	b.Close()
	if got, err := r.Read(); err == nil || len(got) != 0 {
		t.Fatal("unexpected frame at EOF")
	}
}
func BenchmarkFlowBuffer(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		s := Borrow(false, false)
		s.Bytes()[0] = 1
		s.Release()
	}
}

func TestConnectedPacketReader(t *testing.T) {
	peer, e := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if e != nil {
		t.Fatal(e)
	}
	defer peer.Close()
	c, e := net.DialUDP("udp4", nil, peer.LocalAddr().(*net.UDPAddr))
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	r := NewReader(c, true)
	defer r.Release()
	c.SetReadDeadline(time.Now().Add(3 * time.Second))
	for _, n := range []int{1, 1537, 8192, 20} {
		b := bytes.Repeat([]byte{byte(n)}, n)
		if _, e := peer.WriteToUDP(b, c.LocalAddr().(*net.UDPAddr)); e != nil {
			t.Fatal(e)
		}
		got, e := r.Read()
		if e != nil || !bytes.Equal(b, got) {
			t.Fatal(n, len(got), e)
		}
	}
	c.SetReadDeadline(time.Now().Add(10 * time.Millisecond))
	if _, e = r.Read(); e == nil {
		t.Fatal("missed deadline")
	}
}

func TestStreamReaderGrowth(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	a.SetDeadline(time.Now().Add(3 * time.Second))
	r := NewReader(a, false)
	defer r.Release()
	data := bytes.Repeat([]byte("sample"), 16000)
	go b.Write(data)
	for offset := 0; offset < len(data); {
		chunk, e := r.Read()
		if e != nil || len(chunk) == 0 || !bytes.Equal(chunk, data[offset:offset+len(chunk)]) {
			t.Fatal(offset, e)
		}
		if offset > 0 && len(r.scratch.data) != 32<<10 {
			t.Fatal("missing growth")
		}
		offset += len(chunk)
	}
}
