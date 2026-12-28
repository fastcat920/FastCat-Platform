package packet

import (
	"bytes"
	"net/netip"
	"sync"
	"testing"

	"golang.org/x/net/dns/dnsmessage"
)

func packDNS(t testing.TB, m dnsmessage.Message) []byte {
	t.Helper()
	wire, err := m.Pack()
	if err != nil {
		t.Fatal(err)
	}
	return wire
}

func dnsQuery(name string, typ dnsmessage.Type) dnsmessage.Message {
	return dnsmessage.Message{
		Header:    dnsmessage.Header{ID: 42, RecursionDesired: true},
		Questions: []dnsmessage.Question{{Name: dnsmessage.MustNewName(name), Type: typ, Class: dnsmessage.ClassINET}},
	}
}

func TestDNSFamilySetting(t *testing.T) {
	d := nameTable{noAAAA: true}
	for _, typ := range []dnsmessage.Type{dnsmessage.TypeA, dnsmessage.TypeAAAA} {
		wire, e := d.answer(packDNS(t, dnsQuery("sample.example.", typ)))
		var m dnsmessage.Message
		if e != nil || m.Unpack(wire) != nil || m.RCode != dnsmessage.RCodeSuccess || (len(m.Answers) == 1) != (typ == dnsmessage.TypeA) {
			t.Fatal(typ, e, m)
		}
	}
}
func TestDNSRepeat(t *testing.T) {
	var d nameTable
	for i, name := range []string{"MiXeD.example.", "mixed.EXAMPLE."} {
		for _, typ := range []dnsmessage.Type{dnsmessage.TypeA, dnsmessage.TypeAAAA, dnsmessage.TypeTXT} {
			m := dnsQuery(name, typ)
			m.ID += uint16(i)
			m.RecursionDesired = i == 0
			want := dnsmessage.Message{
				Header:    dnsmessage.Header{ID: m.ID, Response: true, RecursionDesired: m.RecursionDesired, RecursionAvailable: true},
				Questions: m.Questions,
			}
			r := dnsmessage.Resource{Header: dnsmessage.ResourceHeader{Name: m.Questions[0].Name, Type: typ, Class: dnsmessage.ClassINET, TTL: 15}}
			switch typ {
			case dnsmessage.TypeA:
				r.Body = &dnsmessage.AResource{A: [4]byte{198, 18, 0, 1}}
			case dnsmessage.TypeAAAA:
				r.Body = &dnsmessage.AAAAResource{AAAA: netip.MustParseAddr("fd52:fc:1::1").As16()}
			}
			if r.Body != nil {
				want.Answers = []dnsmessage.Resource{r}
			}
			got, err := d.answer(packDNS(t, m))
			if err != nil || !bytes.Equal(got, packDNS(t, want)) {
				t.Fatalf("answer for %s %v: %x (%v)", name, typ, got, err)
			}
		}
	}
	for _, addr := range []string{"198.18.0.1", "fd52:fc:1::1"} {
		if name, ok := d.host(netip.MustParseAddr(addr)); !ok || name != "mixed.example" {
			t.Fatalf("%s -> %q", addr, name)
		}
	}
}

func TestDNSMalformed(t *testing.T) {
	m := dnsQuery("test.example.", dnsmessage.TypeA)
	rr := dnsmessage.Resource{Header: dnsmessage.ResourceHeader{Name: m.Questions[0].Name, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET, TTL: 15}, Body: &dnsmessage.AResource{A: [4]byte{1, 2, 3, 4}}}
	var d nameTable
	for i := range 6 {
		q := m
		switch i {
		case 0:
			q.Questions = nil
		case 1:
			q.Questions = append(q.Questions, q.Questions[0])
		case 2:
			q.Response = true
		case 3:
			q.Answers = []dnsmessage.Resource{rr}
		case 4:
			q.Authorities = []dnsmessage.Resource{rr}
		case 5:
			q.Additionals = []dnsmessage.Resource{rr}
		}
		wire := packDNS(t, q)
		if i >= 3 {
			wire = wire[:len(wire)-1]
		}
		if _, err := d.answer(wire); err != errDNS {
			t.Fatalf("case %d: %v", i, err)
		}
	}
	if len(d.names) != 0 {
		t.Fatal("malformed query assigned an address")
	}
}

func TestDNSOwnership(t *testing.T) {
	var d nameTable
	var wg sync.WaitGroup
	for i := range 64 {
		wg.Go(func() {
			ip, err := d.address("shared.example", i%2 == 0)
			if h, ok := d.host(ip); err != nil || !ok || h != "shared.example" {
				t.Error(ip, h, err)
			}
		})
	}
	wg.Wait()
	if len(d.names) != 1 {
		t.Fatal("duplicate address")
	}
	d.names = append(d.names, make([]string, 65533)...)
	q := dnsQuery("other.example.", dnsmessage.TypeA)
	wire, err := d.answer(packDNS(t, q))
	if err != nil {
		t.Fatal(err)
	}
	q.Response = true
	q.RecursionAvailable = true
	q.RCode = dnsmessage.RCodeServerFailure
	if !bytes.Equal(wire, packDNS(t, q)) {
		t.Fatal("capacity failure changed")
	}
	if ip, err := d.address("shared.example", false); err != nil || ip != netip.MustParseAddr("198.18.0.1") {
		t.Fatal("ownership changed at capacity")
	}
}

func BenchmarkDNSRepeat(b *testing.B) {
	query := packDNS(b, dnsQuery("api.example.org.", dnsmessage.TypeA))
	var d nameTable
	if _, err := d.answer(query); err != nil {
		b.Fatal(err)
	}
	b.Run("serial", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if _, err := d.answer(query); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("parallel", func(b *testing.B) {
		b.ReportAllocs()
		b.RunParallel(func(pb *testing.PB) {
			for pb.Next() {
				if _, err := d.answer(query); err != nil {
					b.Error(err)
					return
				}
			}
		})
	})
}
