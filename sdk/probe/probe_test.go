package probe

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"strings"
	"testing"
)

type key struct{ k *ecdsa.PrivateKey }

func (k key) PublicDER() []byte { b, _ := x509.MarshalPKIXPublicKey(&k.k.PublicKey); return b }
func (k key) SignMessage(m []byte) []byte {
	h := sha256.Sum256(m)
	b, _ := ecdsa.SignASN1(rand.Reader, k.k, h[:])
	return b
}
func TestLocalDevice(t *testing.T) {
	k, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	got := Run("", key{k})
	t.Log(got)
	if !strings.HasPrefix(got, "PASS ") || !strings.Contains(got, "stream=32768 datagram=800 mode=loopback") {
		t.Fatal(got)
	}
	if !strings.HasPrefix(Run("bad-config", key{k}), "FAIL ") {
		t.Fatal("invalid config fell back to local")
	}
}
