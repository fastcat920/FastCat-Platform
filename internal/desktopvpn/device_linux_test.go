//go:build !android

package desktopvpn

import (
	"bytes"
	"context"
	"fmt"
	"github.com/vishvananda/netlink"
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

func TestFullLinuxAdapter(t *testing.T) {
	if os.Getenv("FCP_ISOLATED_TUN") != "1" {
		t.Skip("isolated namespace only")
	}
	ifs, e := net.Interfaces()
	if e != nil || len(ifs) != 1 || ifs[0].Name != "lo" {
		t.Fatal("expected empty namespace")
	}
	if d, e := helperAdapter("/tmp/lab/fcp-tun", true); e == nil {
		d.Close()
		t.Fatal("accepted missing system resolver")
	}
	physical := &netlink.Dummy{LinkAttrs: netlink.LinkAttrs{Name: "uplink0"}}
	if err := netlink.LinkAdd(physical); err != nil {
		t.Fatal(err)
	}
	defer netlink.LinkDel(physical)
	if err := netlink.LinkSetUp(physical); err != nil {
		t.Fatal(err)
	}
	a, _ := netlink.ParseAddr("192.0.2.1/24")
	if err := netlink.AddrAdd(physical, a); err != nil {
		t.Fatal(err)
	}
	_, dst, _ := net.ParseCIDR("0.0.0.0/0")
	if err := netlink.RouteAdd(&netlink.Route{LinkIndex: physical.Index, Dst: dst, Scope: netlink.SCOPE_LINK}); err != nil {
		t.Fatal(err)
	}
	d, e := helperAdapter("/tmp/lab/fixture", true)
	if e != nil {
		t.Fatal(e)
	}
	defer d.Close()
	bound, err := netlink.RouteGetWithOptions(net.ParseIP("203.0.113.23"), &netlink.RouteGetOptions{Oif: "uplink0"})
	if err != nil || len(bound) != 1 || bound[0].LinkIndex != physical.Index {
		t.Fatal("recursive tunnel", bound, err)
	}
	for _, ip := range []string{"203.0.113.23", "2001:db8::1"} {
		addr := net.JoinHostPort(ip, "443")
		conn, e := net.DialTimeout("udp", addr, time.Second)
		if e != nil {
			t.Fatal(ip, e)
		}
		conn.SetDeadline(time.Now().Add(time.Second))
		if _, e = conn.Write([]byte("full-tunnel")); e != nil {
			t.Fatal(e)
		}
		conn.Close()
		l := d.(*lease)
		l.SetReadDeadline(time.Now().Add(time.Second))
		buf := make([]byte, 1600)
		for {
			n, e := l.Read(buf)
			if e != nil {
				t.Fatal(ip, n, e)
			}
			// Ignore unsolicited neighbour discovery from the newly created link.
			if !bytes.HasSuffix(buf[:n], []byte("full-tunnel")) {
				continue
			}
			dst := net.ParseIP(ip)
			if n >= 40 && buf[0]>>4 == 6 && dst.Equal(net.IP(buf[24:40])) || n >= 20 && buf[0]>>4 == 4 && dst.Equal(net.IP(buf[16:20])) {
				break
			}
			t.Fatal("unexpected destination", ip, n)
		}
	}
	d.Close()
	if _, e := net.InterfaceByName("fastcat0"); e == nil {
		t.Fatal("leaked adapter")
	}
}
