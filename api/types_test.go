package api

import (
	"crypto/ed25519"
	"crypto/rand"
	"testing"
	"time"
)

func TestGrantScope(t *testing.T) {
	pub, k, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(12500, 0)
	c := Claims{ID: "one", Agent: "exit", Device: "d", Account: "a", Line: "l", Issued: 12500, Expires: 16100, Key: "pk"}
	token := c.Sign(k)
	if got, e := Verify(token, pub, "exit", "pk", now); e != nil || got != c {
		t.Fatal(e)
	}
	reject := func(token []byte, node, key string, n time.Time) {
		t.Helper()
		if _, e := Verify(token, pub, node, key, n); e == nil {
			t.Fatal("unexpected authorization")
		}
	}
	reject(token, "other", "pk", now)
	reject(token, "exit", "another", now)
	reject(token, "exit", "pk", now.Add(time.Hour))
	reject(token, "exit", "pk", now.Add(-time.Minute))
	for i := range token {
		token[i] ^= 1
		reject(token, "exit", "pk", now)
		token[i] ^= 1
	}
	c.Expires++
	reject(c.Sign(k), "exit", "pk", now)
}
