package policy

import (
	"fmt"
	"net/netip"
	"slices"
	"testing"
)

func indexConfig(n int) Config {
	c := Config{Default: "direct"}
	for i := 0; i < n; i++ {
		r := Rule{Priority: i + 100, Action: "deny"}
		switch i % 4 {
		case 0:
			r.Domain = fmt.Sprintf("d%d.invalid", i)
		case 1:
			r.Domain = fmt.Sprintf("full:d%d.invalid", i)
		case 2:
			r.Prefix = fmt.Sprintf("203.0.%d.%d/32", i/256, i%256)
		case 3:
			r.From = uint16(10000 + i)
		}
		c.Rules = append(c.Rules, r)
	}
	return c
}

func TestIndexEquivalence(t *testing.T) {
	small, err := New(indexConfig(20), nil, nil)
	if err != nil || small.index != nil {
		t.Fatalf("small list: %v", err)
	}
	c := indexConfig(512)
	c.Rules = append(c.Rules,
		Rule{Priority: 1, Domain: "test.invalid", Action: "dns:1.1.1.1:53"},
		Rule{Priority: 2, Domain: "geosite:demo", Network: "udp", Action: "deny"},
		Rule{Priority: 3, Domain: "full:test.invalid", Prefix: "203.0.113.0/24", Network: "tcp", Action: "direct"},
		Rule{Priority: 4, Domain: "keyword:special", From: 400, To: 500, Action: "deny"},
		Rule{Priority: 5, Domain: "regexp:^app[0-9]+", Action: "direct"},
		Rule{Priority: 6, Prefix: "geoip:demo", Action: "deny"},
		Rule{Priority: 7, Domain: "test.invalid", From: 443, Action: "deny"},
		Rule{Priority: 8, Domain: "test.invalid", Action: "direct"},
		Rule{Priority: 9, Prefix: "2001:db8::/32", From: 53, Action: "deny"},
		Rule{Priority: 10, Prefix: "2001:db8:1234::/48", Action: "direct"},
		Rule{Priority: 11, Prefix: "203.0.113.0/24", From: 53, Action: "direct"},
		Rule{Priority: 12, Prefix: "203.0.113.0/24", Action: "deny"},
		Rule{Priority: 13, From: 80, Network: "udp", Action: "deny"},
		Rule{Priority: 14, From: 80, Action: "direct"},
		Rule{Priority: 15, Domain: "full:d1.invalid", Prefix: "geoip:demo", Action: "deny"},
	)
	slices.Reverse(c.Rules)
	e, err := New(c, nil, nil)
	if err != nil || e.index == nil || len(e.dnsRules) != 1 {
		t.Fatalf("large list: %v", err)
	}
	for i := range e.rules {
		r := &e.rules[i]
		if r.geoKey != "" {
			r.geo = &geoSet{suffix: map[string]bool{"test.invalid": true}, networks: map[int]map[netip.Prefix]bool{24: {netip.MustParsePrefix("198.51.100.0/24"): true}}}
		}
	}
	linear := &Engine{rules: e.rules, fallback: e.fallback}
	for _, ip := range []netip.Addr{{}, netip.MustParseAddr("203.0.113.8"), netip.MustParseAddr("203.0.1.254"), netip.MustParseAddr("198.51.100.1"), netip.MustParseAddr("2001:db8:1234::1"), netip.MustParseAddr("8.8.8.8")} {
		for _, host := range []string{"", "test.invalid", "x.test.invalid", "notest.invalid", "special.test.invalid", "app123.invalid", "d1.invalid", "x.d1.invalid", "x.d508.invalid", "d509.invalid"} {
			for _, network := range []string{"tcp", "udp"} {
				for _, port := range []uint16{53, 80, 443, 500, 10003, 10511, 65535} {
					want := linear.decision(network, host, ip, port)
					if got := e.decision(network, host, ip, port); got != want {
						t.Fatalf("%s %s %s %d indexed %+v linear %+v", network, host, ip, port, got, want)
					}
				}
			}
		}
	}
}
func TestIndexedPreview(t *testing.T) {
	c := indexConfig(512)
	c.Rules = append(c.Rules, Rule{Priority: 2, Domain: "demo.invalid", Action: "dns:1.1.1.1:53"}, Rule{Priority: 3, Prefix: "203.0.113.0/24", Action: "deny"}, Rule{Priority: 4, Domain: "demo.invalid", Action: "direct"})
	for _, tc := range []struct {
		resolved string
		want     Preview
	}{
		{"", Preview{Resolver: 2, Priority: 3, Depends: "ip"}},
		{"203.0.113.9", Preview{Resolver: 2, Priority: 3, Action: "deny"}},
		{"8.8.8.8", Preview{Resolver: 2, Priority: 4, Action: "direct"}},
	} {
		got, err := Simulate(c, "tcp", "demo.invalid", tc.resolved, 443)
		if err != nil || got != tc.want {
			t.Fatal(got, err)
		}
	}
	c.Rules = append(c.Rules, Rule{Priority: 1, Domain: "geosite:demo", Action: "deny"})
	if got, err := Simulate(c, "tcp", "demo.invalid", "", 443); err != nil || got.Depends != "geo" || got.Priority != 1 {
		t.Fatal(got, err)
	}
}
func BenchmarkRouteIndex(b *testing.B) {
	e, err := New(indexConfig(4096), nil, nil)
	if err != nil {
		b.Fatal(err)
	}
	for _, tc := range []struct {
		name, host, addr string
		port             uint16
	}{
		{"suffix", "www.d4092.invalid", "8.8.8.8", 443},
		{"exact", "d4093.invalid", "8.8.8.8", 443},
		{"prefix", "", "203.0.15.254", 443},
		{"port", "", "8.8.8.8", 14095},
		{"miss", "example.invalid", "8.8.8.8", 443},
		{"first", "d0.invalid", "8.8.8.8", 443},
	} {
		ip := netip.MustParseAddr(tc.addr)
		for _, mode := range []string{"linear", "index"} {
			use := e
			if mode == "linear" {
				use = &Engine{rules: e.rules, fallback: e.fallback}
			}
			b.Run(tc.name+"/"+mode, func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					use.decision("tcp", tc.host, ip, tc.port)
				}
			})
		}
	}
}
