package checkout

import (
	"fastcat.local/platform/api"
	"strings"
	"testing"
)

func TestBoundedLink(t *testing.T) {
	key := []byte(strings.Repeat("a", 32))
	for _, base := range []string{"http://test.invalid", "https://a@test.invalid", "https://test.invalid?", "https://test.invalid#", "https://test.invalid/a?b"} {
		if _, e := New(base, key); e == nil {
			t.Fatal(base)
		}
	}
	g, e := New("https://checkout.example.invalid/open", key)
	if e != nil {
		t.Fatal(e)
	}
	o := api.Order{ID: strings.Repeat("f", 48), State: "pending", Quote: api.Quote{Payable: 10024}, Expires: 2000}
	link, e := g.Link(o, 100)
	if e != nil {
		t.Fatal(e)
	}
	v, e := g.Read(link, 101)
	if e != nil || v.Order != o.ID || v.Amount != 10024 || v.Until != 400 {
		t.Fatal("mismatch")
	}
	for _, link := range []string{link + "0", strings.Replace(link, "ticket=", "ticket=X", 1), strings.Replace(link, "checkout.", "other.", 1)} {
		if _, e := g.Read(link, 101); e == nil {
			t.Fatal("tamper")
		}
	}
	if _, e := g.Read(link, 400); e == nil {
		t.Fatal("expired")
	}
	o.State = "paid"
	if _, e := g.Link(o, 300); e == nil {
		t.Fatal("paid")
	}
}
