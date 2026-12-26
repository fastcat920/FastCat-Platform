package operations

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestBrokerLimits(t *testing.T) {
	raw := `{"account":"ops","region":"west","kind":"host","monthly":0}`
	for _, v := range []string{"[]", "[" + raw + "," + raw + "]", "[{}]", `[{"account":"ops","region":"west","kind":"host","monthly":-1}]`} {
		if _, e := ReadCatalog(v); e == nil {
			t.Fatal("malformed offer list")
		}
	}
	c, e := ReadCatalog("[" + raw + "]")
	if e != nil {
		t.Fatal(e)
	}
	key := strings.Repeat("b", 32)
	for _, url := range []string{"http://broker.invalid", "https://user@broker.invalid", "https://broker.invalid?token=a"} {
		if _, e := NewBroker(url, key, c, nil); e == nil {
			t.Fatal("bad endpoint")
		}
	}
	var calls atomic.Int32
	svc := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		http.Redirect(w, r, "/elsewhere", 307)
	}))
	defer svc.Close()
	b, e := NewBroker(svc.URL, key, c, svc.Client().Transport)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = b.Lookup(t.Context(), strings.Repeat("b", 48)); e == nil || calls.Load() != 1 {
		t.Fatal("followed a redirect or accepted invalid receipt")
	}
	if _, e = b.Lookup(t.Context(), "../path"); e == nil || calls.Load() != 1 {
		t.Fatal("invalid id")
	}
}
