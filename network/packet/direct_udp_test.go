package packet

import (
	"bytes"
	"net"
	"testing"
	"time"
)

func TestDirectUDPHasNoTunnelFraming(t *testing.T) {
	server, e := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if e != nil {
		t.Fatal(e)
	}
	defer server.Close()
	peer, e := net.DialUDP("udp4", nil, server.LocalAddr().(*net.UDPAddr))
	if e != nil {
		t.Fatal(e)
	}
	defer peer.Close()
	app, bridge := net.Pipe()
	defer app.Close()
	done := make(chan struct{})
	go func() { datagrams(bridge, DirectUDP{peer}); close(done) }()
	deadline := time.Now().Add(3 * time.Second)
	app.SetDeadline(deadline)
	server.SetDeadline(deadline)
	payload := bytes.Repeat([]byte{1, 2, 3}, 600)
	buf := make([]byte, len(payload)+8)
	if _, e = app.Write(payload); e != nil {
		t.Fatal(e)
	}
	n, from, e := server.ReadFromUDP(buf)
	if e != nil || !bytes.Equal(buf[:n], payload) {
		t.Fatal("uplink", n, e)
	}
	if _, e = server.WriteToUDP(payload, from); e != nil {
		t.Fatal(e)
	}
	n, e = app.Read(buf)
	if e != nil || !bytes.Equal(buf[:n], payload) {
		t.Fatal("downlink", n, e)
	}
	app.Close()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("socket did not close")
	}
}
