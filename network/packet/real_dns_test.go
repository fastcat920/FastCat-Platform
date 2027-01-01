package packet

import (
	"context"
	"errors"
	"golang.org/x/net/dns/dnsmessage"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"
)

func TestRealDNSResolutionAndIsolation(t *testing.T) {
	var p Stack
	var calls atomic.Int32
	a := netip.MustParseAddr("203.0.113.7")
	b := netip.MustParseAddr("2001:db8::42")
	ask := func(name string, typ dnsmessage.Type) dnsmessage.Message {
		t.Helper()
		bytes, e := p.dns.answer(packDNS(t, dnsQuery(name+".", typ)))
		var answer dnsmessage.Message
		if e != nil || answer.Unpack(bytes) != nil || answer.ID != 42 {
			t.Fatal(e, answer)
		}
		return answer
	}
	if got := ask("old.example", dnsmessage.TypeA).Answers[0].Body.(*dnsmessage.AResource).A; got[0] != 198 {
		t.Fatal(got)
	}
	p.SetResolver(func(ctx context.Context, name string, six bool) ([]netip.Addr, error) {
		calls.Add(1)
		if name == "bad.example" {
			return nil, errors.New("lookup failed")
		}
		if name == "internal.example" {
			return []netip.Addr{resolver, pool4.Addr(), netip.MustParseAddr("192.168.1.1")}, nil
		}
		if six {
			return []netip.Addr{b}, nil
		}
		return []netip.Addr{a}, nil
	})
	if got := ask("first.example", dnsmessage.TypeA); len(got.Answers) != 1 || got.Answers[0].Body.(*dnsmessage.AResource).A != a.As4() {
		t.Fatal(got)
	}
	if got := ask("first.example", dnsmessage.TypeAAAA); len(got.Answers) != 1 || got.Answers[0].Body.(*dnsmessage.AAAAResource).AAAA != b.As16() {
		t.Fatal(got)
	}
	p.SetNoAAAA(true)
	if got := ask("first.example", dnsmessage.TypeAAAA); len(got.Answers) != 0 || calls.Load() != 2 {
		t.Fatal(got, calls.Load())
	}
	for _, name := range []string{"bad.example", "internal.example"} {
		if got := ask(name, dnsmessage.TypeA); got.RCode != dnsmessage.RCodeServerFailure || len(got.Answers) != 0 {
			t.Fatal(got)
		}
	}
	resolve := func(ip netip.Addr) (string, bool) { return ResolvedDomain(p.dns.real.Load().annotate(t.Context(), ip)) }
	if hint, ok := resolve(a); !ok || hint != "first.example" {
		t.Fatal(hint, ok)
	}
	ask("other.example", dnsmessage.TypeA)
	if hint, ok := resolve(a); !ok || hint != "" {
		t.Fatal("shared IP inherited another domain", hint, ok)
	}
	if h, ok := p.dns.host(a); !ok || h != a.String() {
		t.Fatal(h, ok)
	}
	p.SetResolver(nil)
	if _, ok := resolve(a); ok {
		t.Fatal("mapping survived a policy switch")
	}
	if name, ok := p.dns.host(netip.MustParseAddr("198.18.0.1")); !ok || name != "old.example" {
		t.Fatal("in-flight synthetic addresses lost")
	}
}

func TestRealDNSBoundedHints(t *testing.T) {
	var p Stack
	p.SetResolver(func(context.Context, string, bool) ([]netip.Addr, error) { return nil, nil })
	d := p.dns.real.Load()
	now := time.Now()
	for i := range maxRealNames {
		if !d.record(netip.AddrFrom4([4]byte{203, 0, byte(i >> 8), byte(i)}), "first.example", now) {
			t.Fatal(i)
		}
	}
	last := netip.MustParseAddr("198.51.100.7")
	if d.record(last, "new.example", now) {
		t.Fatal("hint table not bounded")
	}
	if !d.record(last, "new.example", now.Add(realTTL)) || len(d.hints) != 1 {
		t.Fatal("stale hints were not released")
	}
}
