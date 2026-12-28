package protocol

import (
	"bytes"
	"context"
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"fastcat.local/platform/internal/testenv"
)

// Drop actual QUIC packets after the handshake, not decoded stream data.
// Neither endpoint is allowed to reach anything outside loopback.
func TestReliableStreamUnderLoss(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	cert, roots, e := testenv.Identity("test.invalid")
	if e != nil {
		t.Fatal(e)
	}
	ln, stop, e := ListenManaged("127.0.0.1:0", cert)
	if e != nil {
		t.Fatal(e)
	}
	defer stop()
	bridge, e := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if e != nil {
		t.Fatal(e)
	}
	defer bridge.Close()
	var losses atomic.Int32
	var active atomic.Bool
	dst := ln.Addr().(*net.UDPAddr).AddrPort()
	go func() {
		b := make([]byte, 65535)
		client := dst
		count := 0
		for {
			n, src, err := bridge.ReadFromUDPAddrPort(b)
			if err != nil {
				return
			}
			to := dst
			if src == dst {
				to = client
			} else {
				client = src
				if active.Load() && n > 500 {
					count++
					if count%20 == 0 {
						losses.Add(1)
						continue
					}
				}
			}
			if _, err = bridge.WriteToUDPAddrPort(b[:n], to); err != nil {
				return
			}
		}
	}()
	c, e := DialPeer(ctx, bridge.LocalAddr().String(), "test.invalid", roots, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer c.CloseWithError(0, "done")
	peer, e := ln.Accept(ctx)
	if e != nil {
		t.Fatal(e)
	}
	s, e := c.OpenStreamSync(ctx)
	if e != nil {
		t.Fatal(e)
	}
	deadline, _ := ctx.Deadline()
	s.SetDeadline(deadline)
	active.Store(true)
	want := make([]byte, 512<<10)
	for i := range want {
		want[i] = byte(i*13 + i/257)
	}
	sent := make(chan error, 1)
	go func() {
		_, err := s.Write(want)
		if err == nil {
			err = s.Close()
		}
		sent <- err
	}()
	reader, e := peer.AcceptStream(ctx)
	if e != nil {
		t.Fatal(e)
	}
	reader.SetDeadline(deadline)
	got, e := io.ReadAll(io.LimitReader(reader, int64(len(want)+1)))
	if e != nil || !bytes.Equal(want, got) || losses.Load() == 0 {
		t.Fatal(e, len(got), losses.Load())
	}
	if err := <-sent; err != nil {
		t.Fatal(err)
	}
	t.Log("payload bytes", len(got), "dropped QUIC packets", losses.Load())
}
