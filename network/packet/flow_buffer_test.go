package packet

import (
	"bytes"
	"io"
	"net"
	"testing"
	"time"
)

func TestReassembledDatagrams(t *testing.T) {
	c := echoConn(t, "udp")
	if e := c.SetDeadline(time.Now().Add(5 * time.Second)); e != nil {
		t.Fatal(e)
	}
	b := make([]byte, 65535)
	for _, size := range []int{63, 1537, 8193, 16384, 64} {
		want := bytes.Repeat([]byte{byte(size)}, size)
		if _, e := c.Write(want); e != nil {
			t.Fatal(e)
		}
		n, e := c.Read(b)
		if e != nil || !bytes.Equal(b[:n], want) {
			t.Fatal(size, n, e)
		}
	}
}

var _ net.Conn = localDatagram{}

func TestDifferentNamesSameBucket(t *testing.T) {
	d := nameTable{names: []string{"one", "two"}, ids: map[uint32]uint16{7: 1}, collisions: map[string]uint16{"two": 2}}
	if d.lookup(7, "one") != 1 || d.lookup(7, "two") != 2 || d.lookup(7, "unknown") != 0 {
		t.Fatal("DNS collision")
	}
}

func TestStreamPromotionIntegrity(t *testing.T) {
	c := echoConn(t, "tcp")
	if err := c.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	for _, size := range []int{1, 4095, 4096, 4097, 16385, 65536, 13} {
		want := make([]byte, size)
		for i := range want {
			want[i] = byte(i*31 + size)
		}
		if n, e := c.Write(want); e != nil || n != size {
			t.Fatal(n, e)
		}
		got := make([]byte, size)
		if _, e := io.ReadFull(c, got); e != nil || !bytes.Equal(got, want) {
			t.Fatal(size, e)
		}
	}
}
