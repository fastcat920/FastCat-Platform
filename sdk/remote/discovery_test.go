package remote

import (
	"bytes"
	"crypto/ed25519"
	"testing"
	"time"
)

func TestDiscovery(t *testing.T) {
	pub, key, _ := ed25519.GenerateKey(nil)
	now := time.Now()
	b := Bootstrap{Deployment: "live", PublicKey: pub, Minimum: 1, URLs: []string{"https://cfg.example.org/fastcat-v2.json"}}
	raw, e := SignDiscovery("live", 2, now, []string{"https://a.example.org", "https://b.example.org"}, key)
	d, err := b.Verify(raw, now)
	if e != nil || err != nil || len(d.APIs) != 2 || d.API != d.APIs[0] || bytes.Contains(raw, []byte("features")) {
		t.Fatal(e, err)
	}
	for _, v := range [][]byte{bytes.Replace(raw, []byte("a.example"), []byte("c.example"), 1), bytes.Replace(raw, []byte("\"apis\""), []byte("\"api\":\"https://evil.example\",\"apis\""), 1)} {
		if _, e = b.Verify(v, now); e == nil {
			t.Fatal("tampered")
		}
	}
	if _, e = b.Verify(raw, now.Add(31*24*time.Hour)); e == nil {
		t.Fatal("expired")
	}
	for _, v := range [][]string{{"http://a.example.org"}, {"https://a.example.org/path"}, {"https://a.example.org", "https://a.example.org"}} {
		if ValidOrigins(v) {
			t.Fatal(v)
		}
	}
}
