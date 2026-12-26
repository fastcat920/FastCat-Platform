package policy

import (
	"bufio"
	"bytes"
	"fmt"
	"github.com/shadowsocks/go-shadowsocks2/core"
	"github.com/shadowsocks/go-shadowsocks2/socks"
	"google.golang.org/protobuf/encoding/protowire"
	"io"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNativeSS(t *testing.T) {
	p := Proxy{Protocol: "shadowsocks", Method: "chacha20-ietf-poly1305", Password: "fixture", Address: "ss.example.org", Port: 443}
	dest := socks.ParseAddr("8.8.8.8:53")
	// Separate peers keep their normal independent replay filters.
	if mode := os.Getenv("FCP_SS_TEST_PEER"); mode != "" {
		cipher, err := core.PickCipher(p.Method, nil, p.Password)
		if err != nil {
			t.Fatal(err)
		}
		if mode == "tcp" {
			l, e := net.Listen("tcp", "127.0.0.1:0")
			if e != nil {
				t.Fatal(e)
			}
			defer l.Close()
			fmt.Println(l.Addr())
			c, e := l.Accept()
			if e != nil {
				t.Fatal(e)
			}
			defer c.Close()
			x := cipher.StreamConn(c)
			addr, e := socks.ReadAddr(x)
			if e != nil || addr.String() != dest.String() {
				t.Fatal(e)
			}
			b := make([]byte, 4)
			if _, e := io.ReadFull(x, b); e != nil {
				t.Fatal(e)
			}
			if _, e = x.Write(b); e != nil {
				t.Fatal(e)
			}
		} else {
			l, e := net.ListenPacket("udp", "127.0.0.1:0")
			if e != nil {
				t.Fatal(e)
			}
			defer l.Close()
			fmt.Println(l.LocalAddr())
			x := cipher.PacketConn(l)
			b := make([]byte, 65536)
			n, addr, e := x.ReadFrom(b)
			if e != nil || !bytes.HasPrefix(b[:n], dest) {
				t.Fatal(e)
			}
			if _, e = x.WriteTo(b[:n], addr); e != nil {
				t.Fatal(e)
			}
		}
		return
	}
	for _, mode := range []string{"tcp", "udp"} {
		t.Run(mode, func(t *testing.T) {
			cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestNativeSS$")
			cmd.Env = append(os.Environ(), "FCP_SS_TEST_PEER="+mode)
			cmd.Stderr = os.Stderr
			out, e := cmd.StdoutPipe()
			if e != nil {
				t.Fatal(e)
			}
			if e = cmd.Start(); e != nil {
				t.Fatal(e)
			}
			scanner := bufio.NewScanner(out)
			if !scanner.Scan() {
				t.Fatal("peer")
			}
			c, e := net.DialTimeout(mode, scanner.Text(), time.Second)
			if e != nil {
				t.Fatal(e)
			}
			defer c.Close()
			c.SetDeadline(time.Now().Add(4 * time.Second))
			x, e := p.wrap(t.Context(), c, mode, dest)
			if e != nil {
				t.Fatal(e)
			}
			if _, e = x.Write([]byte("test")); e != nil {
				t.Fatal(e)
			}
			b := make([]byte, 4)
			if _, e = io.ReadFull(x, b); e != nil || string(b) != "test" {
				t.Fatal(e)
			}
			if e = cmd.Wait(); e != nil {
				t.Fatal(e)
			}
		})
	}
}
func TestNativeGeo(t *testing.T) {
	dir := t.TempDir()
	field := func(k protowire.Number, b []byte) []byte {
		return protowire.AppendBytes(protowire.AppendTag(nil, k, 2), b)
	}
	save := func(name string, entry []byte) {
		data := field(1, append(field(1, []byte("TEST")), field(2, entry)...))
		if e := os.WriteFile(filepath.Join(dir, name+".dat"), data, 0600); e != nil {
			t.Fatal(e)
		}
	}
	save("geosite", append([]byte{8, 2}, field(2, []byte("example.org"))...))
	save("geoip", append(field(1, []byte{8, 8, 8, 0}), 16, 24))
	s := Snapshot{Config: Config{Default: "direct", Rules: []Rule{{Priority: 1, Action: "deny", Domain: "geosite:test"}, {Priority: 2, Action: "proxy:sample", Prefix: "geoip:test"}}}, Proxies: map[string]Proxy{"proxy:sample": {Protocol: "socks", Address: "example.com", Port: 1080}}}
	engine, e := s.Compile(t.Context(), dir, nil, nil)
	if e != nil {
		t.Fatal(e)
	}
	ip := netip.MustParseAddr("8.8.8.8")
	if engine.decision("tcp", "a.example.org", ip, 443).Action != "deny" || engine.decision("tcp", "notexample.org", ip, 443).Action != "proxy:sample" {
		t.Fatal("priority")
	}
	if _, e = engine.Dial(t.Context(), "line", "udp", "8.8.8.8:53"); e == nil {
		t.Fatal("unexpected fallback")
	}
	if _, e = engine.Resolve(t.Context(), "tcp", "127.0.0.1:80"); e == nil {
		t.Fatal("private address")
	}
}

func TestNativeGeoFiles(t *testing.T) {
	dir := os.Getenv("FCP_TEST_GEO_DIR")
	if dir == "" {
		t.Skip("optional GeoSite/GeoIP release fixtures")
	}
	for _, x := range []struct{ key, host string }{{"geosite:bbc", "www.bbc.co.uk"}, {"geosite:netflix", "www.netflix.com"}, {"geoip:us", "8.8.8.8"}} {
		t.Run(x.key, func(t *testing.T) {
			data, e := os.ReadFile(filepath.Join(dir, strings.Split(x.key, ":")[0]+".dat"))
			if e != nil {
				t.Fatal(e)
			}
			g, e := decodeSet(data, x.key)
			if e != nil {
				t.Fatal(e)
			}
			if a, e := netip.ParseAddr(x.host); e == nil {
				if !g.ip(a) {
					t.Fatal("IP miss")
				}
			} else if !g.domain(x.host) {
				t.Fatal("domain miss")
			}
		})
	}
}
