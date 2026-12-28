package split

import (
	"fmt"
	"net/netip"
	"testing"
)

func TestOffline(t *testing.T) {
	p := New(Config{Rules: []Rule{{"private.baidu.com", false}, {"example.com", true}, {"192.168.1.0/24", false}}})
	for h, want := range map[string]bool{"baidu.COM.": true, "notbaidu.com": false, "a.private.baidu.com": false, "foo.example.com": true, "google.cn": false, "gov.cn": true, "192.168.1.2": false, "192.168.2.2": true, "fd00::1": true, "8.8.8.8": false, "223.5.5.5": true, "::ffff:223.5.5.5": true, "2400:3200::1": true, "2001:4860:4860::8888": false, "no-match.org": false, "198.18.0.1": false} {
		if p.Direct(h) != want {
			t.Error(h)
		}
	}
	for i := range 3000 {
		p.Direct(fmt.Sprintf("test%d.invalid", i))
	}
	if len(p.cache) > 1024 {
		t.Fatal("cache")
	}
	for i, n := range prefixes() {
		if !n.Addr().IsGlobalUnicast() || n != n.Masked() || (i > 0 && (!prefixes()[i-1].Addr().Less(n.Addr()) || prefixes()[i-1].Overlaps(n))) {
			t.Fatal(n)
		}
		if !domestic(n.Addr()) {
			t.Fatal(n)
		}
	}
	if domestic(netip.MustParseAddr("127.0.0.1")) {
		t.Fatal("loopback")
	}
}
func BenchmarkMatch(b *testing.B) {
	p := New(Config{})
	for b.Loop() {
		p.Direct("www.baidu.com")
		p.Direct("223.5.5.5")
		p.Direct("vpn.example.org")
	}
}
