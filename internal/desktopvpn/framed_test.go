package desktopvpn

import (
	"bytes"
	"fastcat.local/platform/network/packet"
	"io"
	"net"
	"testing"
)

func TestServiceFrames(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	out, in := framePort{ReadWriteCloser: a}, framePort{ReadWriteCloser: b}
	data := bytes.Repeat([]byte{3}, packet.MTU)
	if _, e := out.Write(append(data, 0)); e == nil {
		t.Fatal("accepted large packet")
	}
	go func() { defer a.Close(); out.Write(data); a.Write([]byte{0xff, 0xff}) }()
	buf := make([]byte, packet.MTU)
	if n, e := in.Read(buf); e != nil || n != len(data) || !bytes.Equal(data, buf) {
		t.Fatal(n, e)
	}
	if _, e := in.Read(buf); e != io.ErrShortBuffer {
		t.Fatal(e)
	}
	if _, e := in.Read(buf); e != io.EOF {
		t.Fatal(e)
	}
}
