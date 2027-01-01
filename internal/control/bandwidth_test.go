package control_test

import (
	"bytes"
	"fastcat.local/platform/api"
	"fastcat.local/platform/network/protocol"
	"fastcat.local/platform/sdk/client"
	"io"
	"testing"
	"time"
)

func TestBandwidthLive(t *testing.T) {
	f := newFixture(t, time.Minute)
	tcp, udp := echo(t)
	roots := f.node(t, tcp, udp)
	ctx := t.Context()
	a := f.device(t)
	_, err := a.Login(ctx, mail, pass, "phone")
	must(t, err)
	conn, err := a.Connect(ctx, f.line, roots)
	must(t, err)
	defer conn.CloseWithError(0, "done")
	stream, err := protocol.Open(ctx, conn, "tcp", tcp)
	must(t, err)
	defer stream.Close()
	stream.SetDeadline(time.Now().Add(30 * time.Second))
	set := func(speed int) {
		_, err := f.db.Exec(ctx, "UPDATE plans SET bandwidth_mbps=$1 WHERE id='test'", speed)
		must(t, err)
		var acc api.Account
		must(t, a.Do(ctx, "GET", "/v1/account", nil, &acc))
		expect(t, acc.Bandwidth == speed, "account bandwidth %d", acc.Bandwidth)
		time.Sleep(350 * time.Millisecond)
	}
	payload := secureRandom(25000)
	buf := make([]byte, len(payload))
	transfer := func(n int) float64 {
		start := time.Now()
		for range n {
			_, err := stream.Write(payload)
			must(t, err)
			_, err = io.ReadFull(stream, buf)
			must(t, err)
			expect(t, bytes.Equal(buf, payload), "TCP data corrupted")
		}
		return float64(n*len(buf)*8) / time.Since(start).Seconds() / 1e6
	}
	set(4)
	roundtrip(t, conn, udp, true)
	transfer(5)
	mbps := transfer(40)
	t.Logf("full-duplex echo %.3f Mbps per direction", mbps)
	expect(t, mbps >= 3.8 && mbps <= 4.2, "incorrect device rate %.3f", mbps)
	b := f.device(t)
	_, err = b.Login(ctx, mail, pass, "laptop")
	must(t, err)
	check := func(user client.Client, label string, want float64) {
		second, err := user.Connect(ctx, f.line, roots)
		must(t, err)
		defer second.CloseWithError(0, "done")
		peer, err := protocol.Open(ctx, second, "tcp", tcp)
		must(t, err)
		defer peer.Close()
		peer.SetDeadline(time.Now().Add(10 * time.Second))
		for range 5 {
			_, err = peer.Write(payload)
			must(t, err)
			_, err = io.ReadFull(peer, buf)
			must(t, err)
			expect(t, bytes.Equal(buf, payload), "warmup corrupted")
		}
		transfer(5)
		start := time.Now()
		secondDone := make(chan error, 1)
		go func() {
			buf := make([]byte, len(payload))
			for range 20 {
				if _, err := peer.Write(payload); err != nil {
					secondDone <- err
					return
				}
				if _, err := io.ReadFull(peer, buf); err != nil {
					secondDone <- err
					return
				}
				if !bytes.Equal(buf, payload) {
					secondDone <- io.ErrUnexpectedEOF
					return
				}
			}
			secondDone <- nil
		}()
		transfer(20)
		must(t, <-secondDone)
		total := float64(40*len(payload)*8) / time.Since(start).Seconds() / 1e6
		t.Logf("%s combined %.3f Mbps per direction", label, total)
		expect(t, total >= want*0.95 && total <= want*1.05, "expected %.1f Mbps, got %.3f", want, total)
	}
	check(a, "same device, two connections", 4)
	check(b, "same account, two devices", 8)
	set(0)
	expect(t, transfer(10) > 5, "existing stream still throttled")
}
