package service

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"fastcat.local/platform/api"
	"math/big"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestExpiredIdentityRecovery(t *testing.T) {
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	dir := t.TempDir()
	now := time.Now()
	rootKey, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	must(e)
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), IsCA: true, BasicConstraintsValid: true, NotBefore: now.Add(-time.Hour * 72), NotAfter: now.Add(time.Hour * 72), KeyUsage: x509.KeyUsageCertSign}
	root, e := x509.CreateCertificate(rand.Reader, ca, ca, rootKey.Public(), rootKey)
	must(e)
	ca, e = x509.ParseCertificate(root)
	must(e)
	pub, _, e := ed25519.GenerateKey(rand.Reader)
	must(e)
	key, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	must(e)
	p8, e := x509.MarshalPKCS8PrivateKey(key)
	must(e)
	old := &x509.Certificate{SerialNumber: big.NewInt(2), DNSNames: []string{api.AgentName("london", "host")}, NotBefore: now.Add(-time.Hour * 48), NotAfter: now.Add(-time.Hour * 24)}
	leaf, e := x509.CreateCertificate(rand.Reader, old, ca, key.Public(), rootKey)
	must(e)
	ident := api.Identity{ID: "london", Role: "host", Root: root, GrantKey: pub, Secret: "dev-only-enrollment-proof-0000000000", Leaf: leaf}
	var calls atomic.Int32
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var b api.Redeem
		if r.URL.Path != "/v1/agent/renew" || r.Method != "POST" || r.Header.Get("Authorization") != "Bearer "+ident.Secret || json.NewDecoder(r.Body).Decode(&b) != nil {
			w.WriteHeader(401)
			return
		}
		csr, err := x509.ParseCertificateRequest(b.CSR)
		if err != nil || csr.CheckSignature() != nil {
			w.WriteHeader(400)
			return
		}
		response := ident
		fresh := *old
		fresh.SerialNumber = big.NewInt(3)
		fresh.NotBefore = now.Add(-time.Minute)
		fresh.NotAfter = now.Add(time.Hour)
		response.Leaf, err = x509.CreateCertificate(rand.Reader, &fresh, ca, csr.PublicKey, rootKey)
		if err != nil {
			w.WriteHeader(500)
			return
		}
		response.Secret = ""
		_ = json.NewEncoder(w).Encode(response)
	}))
	defer ts.Close()
	expired := Credentials{Base: ts.URL, Host: ident, Key: p8}
	if h, err := expired.Runtime(dir, ts.Client()); err == nil || h != nil {
		t.Fatal("expired certificate usable")
	}
	invalid := expired
	invalid.Host.ID = "unassigned"
	if h, err := invalid.ready(t.Context(), dir, ts.Client()); err == nil || h != nil || calls.Load() != 0 {
		t.Fatal("renewed wrong identity")
	}
	blocked := expired
	blocked.Host.Secret += "x"
	if h, err := blocked.ready(t.Context(), dir, ts.Client()); err == nil || h != nil {
		t.Fatal("unapproved renewal")
	}
	h, err := expired.ready(t.Context(), dir, ts.Client())
	must(err)
	if !h.Cert.Leaf.NotAfter.After(now) || bytes.Equal(expired.Key, p8) || calls.Load() != 2 {
		t.Fatal("missing key rotation")
	}
	again, err := Load(dir)
	must(err)
	_, err = again.ready(t.Context(), dir, ts.Client())
	must(err)
	if calls.Load() != 2 || !bytes.Equal(again.Key, expired.Key) {
		t.Fatal("unexpected renewal")
	}
}
