package policy

import (
	"context"
	"errors"
	"fastcat.local/platform/network/transit"
	"golang.org/x/net/dns/dnsmessage"
	"net"
	"net/netip"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

type addresses []netip.Addr

func (a addresses) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) { return a, nil }
func TestPolicy(t *testing.T) {
	var seen string
	bad := func(_ context.Context, _, addr string) (net.Conn, error) {
		seen = addr
		return nil, errors.New("link down")
	}
	e, err := New(Config{Default: "deny", Rules: []Rule{
		{Priority: 20, Domain: "demo.invalid", From: 443, Action: "exit:uk"},
		{Priority: 10, Domain: "restricted.demo.invalid", Action: "deny"},
		{Priority: 30, Prefix: "203.0.113.0/24", From: 80, Network: "tcp", Action: "direct"},
		{Priority: 40, Prefix: "2001:db8:1::/48", Action: "direct"},
	}}, map[string]transit.DialTarget{"uk": bad}, nil)
	if err != nil {
		t.Fatal(err)
	}
	e.resolver = addresses{netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("203.0.113.7")}
	for _, h := range []string{"restricted.demo.invalid:443", "notdemo.invalid:443", "[::ffff:127.0.0.1]:443", "[::1]:80", "169.254.169.254:80", "10.0.0.1:80", "203.0.113.7:443", "[fe80::1%lo0]:443"} {
		if _, err = e.Resolve(t.Context(), "tcp", h); err == nil {
			t.Fatal(h)
		}
	}
	if _, err = e.Resolve(t.Context(), "udp", "203.0.113.7:80"); !errors.Is(err, ErrDenied) {
		t.Fatal(err)
	}
	for _, h := range []string{"[2001:db8:1::2]:53", "203.0.113.7:80"} {
		d, err := e.Resolve(t.Context(), "tcp", h)
		if err != nil || d[0].Action != "direct" {
			t.Fatal(h, d, err)
		}
	}
	_, err = e.Dial(t.Context(), "a", "tcp", "Edge.Demo.invalid.:443")
	if !errors.Is(err, ErrOutlet) || seen != "203.0.113.7:443" {
		t.Fatal(seen, err)
	}
	e.resolver = addresses{}
	if _, err = e.Resolve(t.Context(), "tcp", "unknown.invalid:443"); !errors.Is(err, ErrDNS) {
		t.Fatal(err)
	}
	for _, invalid := range []Config{{Default: "proxy"}, {Default: "exit:missing"}, {Default: "deny", DNS: "127.0.0.1:53"}, {Default: "deny", Rules: []Rule{{Priority: 1, Action: "direct"}, {Priority: 1, Action: "deny"}}}} {
		if _, err = New(invalid, nil, nil); err == nil {
			t.Fatal(invalid)
		}
	}
}
func TestExplicitDNS(t *testing.T) {
	ln, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		var b [4096]byte
		for {
			n, a, err := ln.ReadFrom(b[:])
			if err != nil {
				return
			}
			var m dnsmessage.Message
			if m.Unpack(b[:n]) != nil || len(m.Questions) != 1 {
				continue
			}
			q := m.Questions[0]
			m.Response = true
			m.RecursionAvailable = true
			m.Additionals = nil
			if q.Type == dnsmessage.TypeA && q.Name.String() == "demo.invalid." {
				m.Answers = []dnsmessage.Resource{{Header: dnsmessage.ResourceHeader{Name: q.Name, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET, TTL: 10}, Body: &dnsmessage.AResource{A: [4]byte{203, 0, 113, 8}}}}
			}
			buf, _ := m.Pack()
			_, _ = ln.WriteTo(buf, a)
		}
	}()
	e, err := New(Config{Default: "direct", DNS: ln.LocalAddr().String()}, nil, []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")})
	if err != nil {
		t.Fatal(err)
	}
	got, err := e.Resolve(t.Context(), "tcp", "demo.invalid:443")
	if err != nil || len(got) != 1 || got[0].Address != "203.0.113.8:443" {
		t.Fatal(got, err)
	}
}

func TestBoardDomainModes(t *testing.T) {
	for _, v := range []struct {
		pattern, host string
		deny          bool
	}{
		{"full:example.org", "www.example.org", false}, {"full:example.org", "example.org", true},
		{"keyword:ample", "www.example.org", true}, {"regexp:^www[.]", "www.example.org", true},
		{"example.org", "cdn.example.org", true}, {"example.org", "notexample.org", false},
	} {
		e, err := New(Config{Default: "direct", Rules: []Rule{{Priority: 1, Domain: v.pattern, Action: "deny"}}}, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if (e.decision("tcp", v.host, netip.MustParseAddr("192.0.2.1"), 443).Action == "deny") != v.deny {
			t.Fatal(v)
		}
	}
}

type slowLookup struct{ calls atomic.Int32 }

func (s *slowLookup) LookupNetIP(ctx context.Context, _, _ string) ([]netip.Addr, error) {
	s.calls.Add(1)
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(time.Second):
		return []netip.Addr{netip.MustParseAddr("203.0.113.7")}, nil
	}
}
func TestSharedLookup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e, err := New(Config{Default: "direct"}, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		r := new(slowLookup)
		e.resolver = r
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		first := make(chan error, 1)
		go func() { _, err := e.Resolve(ctx, "tcp", "demo.invalid:80"); first <- err }()
		synctest.Wait()
		for range 24 {
			go func() {
				if _, err := e.Resolve(t.Context(), "udp", "demo.invalid:443"); err != nil {
					t.Error(err)
				}
			}()
		}
		synctest.Wait()
		cancel()
		if !errors.Is(<-first, ErrDNS) {
			t.Error("canceled caller")
		}
		time.Sleep(2 * time.Second)
		if r.calls.Load() != 1 {
			t.Fatal(r.calls.Load())
		}
		if _, err = e.Resolve(t.Context(), "tcp", "demo.invalid:80"); err != nil || r.calls.Load() != 2 {
			t.Fatal("stale result", err)
		}
	})
}
