package service

import (
	"context"
	"net"
	"testing"
	"time"

	"fastcat.local/platform/internal/testenv"
	"fastcat.local/platform/network/protocol"
)

// The relay accepts TCP but never sends a TLS ServerHello. The outer QUIC
// probe expires before the TCP dialer's five second limit.
func TestFrontRelaySelfCheckTimeout(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	cert, roots, err := testenv.Identity("front.example.test")
	if err != nil {
		t.Fatal(err)
	}
	h := Host{Cert: cert, Roots: roots, Role: "front", Port: 40501, StateDir: t.TempDir()}
	p, err := h.start(t.Context(), Spec{
		Listen: "127.0.0.1:0", Role: "front", ProbeName: "exit.example.test",
		Endpoint: Endpoint{Address: ln.Addr().String(), Peer: "relay.example.test"},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer p.close()
	ctx, cancel := context.WithTimeout(t.Context(), 600*time.Millisecond)
	defer cancel()
	if h.probe(ctx, p) == nil || len(p.links) != 1 || p.links[0].Peer != "relay.example.test" || p.links[0].State != "timeout" || p.links[0].MS <= 0 {
		t.Fatalf("missing relay timeout: %+v", p.links)
	}
}

func TestProbeReclaimsMapping(t *testing.T) {
	cert, roots, e := testenv.Identity("exit.example.test")
	if e != nil {
		t.Fatal(e)
	}
	l, closeL, e := protocol.ListenManaged("127.0.0.1:0", cert)
	if e != nil {
		t.Fatal(e)
	}
	defer closeL()
	go func() {
		for {
			if _, err := l.Accept(t.Context()); err != nil {
				return
			}
		}
	}()
	h := Host{Roots: roots, Role: "front", StateDir: t.TempDir()}
	p, e := h.start(t.Context(), Spec{Role: "front", Listen: "127.0.0.1:0", ProbeName: "exit.example.test", Endpoint: Endpoint{Address: l.Addr().String()}})
	if e != nil {
		t.Fatal(e)
	}
	defer p.close()
	for range 17 {
		if err := h.probe(t.Context(), p); err != nil {
			t.Fatal(err)
		}
		until := time.Now().Add(time.Second)
		for p.front.Stats().Active != 0 {
			if time.Now().After(until) {
				t.Fatal("probe mapping retained")
			}
			time.Sleep(time.Millisecond)
		}
	}
}
