package devicegeo

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSource(t *testing.T) {
	p, e := Trusted("127.0.0.1/32,10.10.0.0/16")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = Trusted("0.0.0.0/0"); e == nil {
		t.Fatal("open trust")
	}
	for _, tt := range []struct{ remote, claimed, want string }{
		{"8.8.8.8:123", "1.2.3.4", "8.8.8.8"},
		{"127.0.0.1:123", "1.2.3.4, 8.8.8.8, 10.10.0.15", "8.8.8.8"},
		{"127.0.0.1:123", "2606:4700:4700::1111, 10.10.0.1", "2606:4700:4700::1111"},
		{"127.0.0.1:123", "1.2.3.4, private", ""},
		{"127.0.0.1:123", "1.2.3.4, 100.64.0.1", ""},
		{"127.0.0.1:123", "", ""},
		{"192.168.1.2:12", "1.2.3.4", ""},
		{"[::ffff:8.8.4.4]:12", "", "8.8.4.4"},
		{"[2001:db8::123]:1", "", ""},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = tt.remote
		r.Header.Set("X-Forwarded-For", tt.claimed)
		r.Header.Set("X-Real-IP", "1.1.1.1")
		want, _ := netip.ParseAddr(tt.want)
		if got := p.Source(r); got != want {
			t.Errorf("%v -> %v", tt, got)
		}
	}
}
func TestLabels(t *testing.T) {
	zh, en := (Place{Country: "CN", Region: "广东", RegionEN: "Guangdong", City: "深圳", CityEN: "Shenzhen"}).Labels()
	if zh != "中国 · 广东 · 深圳" || en != "China · Guangdong · Shenzhen" {
		t.Fatal(zh, en)
	}
	if z, _ := provider(providerRecord{ASN: 4134}); z != "中国电信" {
		t.Fatal(z)
	}
	if z, _ := provider(providerRecord{Name: "Unknown routing organization"}); z != "Unknown routing organization" {
		t.Fatal(z)
	}
}
func TestLocalPair(t *testing.T) {
	dir := os.Getenv("FCP_TEST_MMDB")
	if dir == "" {
		t.Skip("set FCP_TEST_MMDB to a local offline City/ASN pair")
	}
	db, e := open(dir)
	if e != nil {
		t.Fatal(e)
	}
	var s Store
	s.switchTo(db, "local")
	defer s.Close()
	for _, ip := range []string{"8.8.8.8", "2606:4700:4700::1111", "114.114.114.114"} {
		p, ok := s.Lookup(netip.MustParseAddr(ip))
		if !ok || p.Country == "" || p.ISP == "" {
			t.Fatalf("lookup failed: %+v", p)
		}
		t.Log(p)
	}
}

type fileSource struct {
	dir    string
	broken bool
}

func (f fileSource) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Host != "download.db-ip.com" || r.URL.RawQuery != "" {
		return nil, os.ErrInvalid
	}
	name := "city.gz"
	if strings.Contains(r.URL.Path, "asn-lite") {
		name = "asn.gz"
	}
	var reader io.ReadCloser
	if name == "asn.gz" && f.broken {
		reader = io.NopCloser(strings.NewReader("truncated"))
	} else {
		file, e := os.Open(filepath.Join(f.dir, name))
		if e != nil {
			return nil, e
		}
		reader = file
	}
	return &http.Response{StatusCode: 200, Body: reader}, nil
}
func TestRefreshLocalPair(t *testing.T) {
	dir := os.Getenv("FCP_TEST_MMDB")
	if dir == "" {
		t.Skip("set FCP_TEST_MMDB to local city.gz and asn.gz fixtures")
	}
	var s Store
	defer s.Close()
	root := t.TempDir()
	now := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
	client := &http.Client{Transport: fileSource{dir, false}}
	if e := s.refresh(t.Context(), client, root, now); e != nil {
		t.Fatal(e)
	}
	client.Transport = fileSource{dir, true}
	if e := s.refresh(t.Context(), client, root, now.Add(24*time.Hour)); e == nil {
		t.Fatal("accepted truncated data")
	}
	if _, ok := s.Lookup(netip.MustParseAddr("8.8.8.8")); !ok || s.Revision() != "dbip-2026-12" {
		t.Fatal("lost previous pair")
	}
	s.Close()
	if e := s.refresh(t.Context(), client, root, now); e != nil || s.Revision() != "dbip-2026-12" {
		t.Fatal("cache restart", e)
	}
}

func TestRepairPartialCache(t *testing.T) {
	root := t.TempDir()
	put := func(p, v string) {
		t.Helper()
		if err := os.WriteFile(p, []byte(v), 0600); err != nil {
			t.Fatal(err)
		}
	}
	mk := func(name string) string {
		t.Helper()
		p := filepath.Join(root, name)
		if err := os.Mkdir(p, 0700); err != nil {
			t.Fatal(err)
		}
		return p
	}
	dest := mk("dbip-2026-12")
	put(filepath.Join(dest, "city.mmdb"), "broken")
	stage := mk("stage")
	put(filepath.Join(stage, "city.mmdb"), "replacement")
	put(filepath.Join(stage, "asn.mmdb"), "replacement")
	if err := publish(stage, dest); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(dest, "city.mmdb")); err != nil || string(b) != "replacement" {
		t.Fatal("incomplete generation still present")
	}
	put(filepath.Join(dest, "unrelated"), "keep")
	if err := publish(mk("stage-2"), dest); err == nil {
		t.Fatal("replaced unrelated files")
	}
	if b, err := os.ReadFile(filepath.Join(dest, "unrelated")); err != nil || string(b) != "keep" {
		t.Fatal("lost unrelated data")
	}
}
