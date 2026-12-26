//go:build !android

package desktopvpn

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"testing"
	"time"

	"fastcat.local/platform/network/packet"
	"fastcat.local/platform/network/protocol"
)

type mockPipe struct{ net.Conn }

func (p mockPipe) CloseWrite() error { return p.Close() }

func TestIsolatedLinuxAdapter(t *testing.T) {
	if os.Getenv("FCP_ISOLATED_TUN") != "1" {
		t.Skip("only in the dedicated network namespace")
	}
	links, e := net.Interfaces()
	if e != nil || len(links) != 1 || links[0].Name != "lo" {
		t.Fatal("expected empty network namespace")
	}
	helper := "/tmp/lab/fcp-tun"
	if _, e := fromHelper("/no/such/file"); e == nil {
		t.Fatal("missing helper must fail")
	}
	d, e := fromHelper(helper)
	if e != nil {
		t.Fatal("adapter", e)
	}
	defer d.Close()
	if other, e := fromHelper(helper); e == nil {
		other.Close()
		t.Fatal("second helper replaced a live adapter")
	}
	iface, e := net.InterfaceByName("fastcat0")
	if e != nil || iface.MTU != packet.MTU || iface.Flags&net.FlagUp == 0 {
		t.Fatal("interface", iface, e)
	}
	stack, e := packet.New(func(ctx context.Context, network, target string) (packet.Pipe, error) {
		if target != "test.fastcat.invalid:443" {
			return nil, fmt.Errorf("unexpected destination %s", target)
		}
		a, b := net.Pipe()
		go func() {
			defer b.Close()
			b.SetDeadline(time.Now().Add(5 * time.Second))
			if network == "tcp" {
				io.Copy(b, b)
				return
			}
			var buf [8192]byte
			for {
				n, e := protocol.ReadPacket(b, buf[:])
				if e != nil {
					return
				}
				if protocol.WritePacket(b, buf[:n]) != nil {
					return
				}
			}
		}()
		return mockPipe{a}, nil
	})
	if e != nil {
		t.Fatal(e)
	}
	session := pump(d, stack)
	defer session.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	resolver := net.Resolver{PreferGo: true, Dial: func(ctx context.Context, netw, addr string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, netw, "100.69.0.2:53")
	}}
	for _, v := range []string{"4", "6"} {
		addresses, e := resolver.LookupIP(ctx, "ip"+v, "test.fastcat.invalid.")
		if e != nil || len(addresses) != 1 {
			t.Fatal("dns", v, addresses, e)
		}
		for _, network := range []string{"tcp", "udp"} {
			peer, e := (&net.Dialer{}).DialContext(ctx, network+v, net.JoinHostPort(addresses[0].String(), "443"))
			if e != nil {
				t.Fatal("dial", network, v, e)
			}
			peer.SetDeadline(time.Now().Add(2 * time.Second))
			msg := bytes.Repeat([]byte(network+v), 300)
			if _, e = peer.Write(msg); e != nil {
				t.Fatal(e)
			}
			b := make([]byte, len(msg))
			_, e = io.ReadFull(peer, b)
			peer.Close()
			if e != nil || !bytes.Equal(b, msg) {
				t.Fatal("exchange", network, v, e)
			}
		}
	}
	if s := session.Stats(); s.Up < 6 || s.Down < 6 {
		t.Fatal(s)
	} else {
		t.Logf("dual stack packets %+v", s)
	}
	session.Close()
	session.Close()
	for until := time.Now().Add(time.Second); time.Now().Before(until); {
		if _, e = net.InterfaceByName("fastcat0"); e != nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("interface survived disconnect")
}
