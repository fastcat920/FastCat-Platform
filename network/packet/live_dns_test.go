package packet

import (
	"golang.org/x/net/dns/dnsmessage"
	"sync"
	"testing"
)

func TestLiveDNSChange(t *testing.T) {
	var p Stack
	q := packDNS(t, dnsQuery("host.example.", dnsmessage.TypeAAAA))
	answer := func() string {
		b, e := p.dns.answer(q)
		var m dnsmessage.Message
		if e != nil || m.Unpack(b) != nil {
			t.Error("invalid DNS response")
			return ""
		}
		if len(m.Answers) == 0 {
			return ""
		}
		return m.Answers[0].Body.GoString()
	}
	first := answer()
	p.SetNoAAAA(true)
	if first == "" || answer() != "" {
		t.Fatal("AAAA override not applied")
	}
	var wg sync.WaitGroup
	wg.Go(func() {
		for i := 0; i < 100; i++ {
			p.SetNoAAAA(i%2 == 0)
		}
	})
	wg.Go(func() {
		for i := 0; i < 100; i++ {
			if a := answer(); a != "" && a != first {
				t.Error("mapping changed")
			}
		}
	})
	wg.Wait()
	p.SetNoAAAA(false)
	if answer() != first {
		t.Fatal("lost active mapping")
	}
}
