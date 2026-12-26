package protocol

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"math/big"
	"testing"
	"time"
)

type testKey struct {
	k      *ecdsa.PrivateKey
	replay []byte
}

func (k *testKey) PublicKey() ([]byte, error) { return x509.MarshalPKIXPublicKey(&k.k.PublicKey) }
func (k *testKey) Sign(m []byte) ([]byte, error) {
	if k.replay != nil {
		return k.replay, nil
	}
	h := sha256.Sum256(m)
	sig, err := ecdsa.SignASN1(rand.Reader, k.k, h[:])
	k.replay = sig
	return sig, err
}

func TestAuthentication(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: []string{"test.invalid"}, NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour), ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	raw, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(raw)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	l, err := Listen("127.0.0.1:0", tls.Certificate{Certificate: [][]byte{raw}, PrivateKey: key})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	addr := l.Addr().String()
	device, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	thief, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer := &testKey{k: device}
	pub, _ := signer.PublicKey()
	ctx, cancel := context.WithTimeout(t.Context(), time.Second*12)
	defer cancel()
	check := func(t *testing.T, k *testKey, grant string, expiry time.Duration, success bool) {
		done := make(chan error, 1)
		go func() {
			conn, e := l.Accept(ctx)
			if e != nil {
				done <- e
				return
			}
			_, e = Accept(ctx, conn, func(_ context.Context, g []byte, hash [32]byte) (Identity, error) {
				if string(g) != "valid" || hash != sha256.Sum256(pub) {
					return Identity{}, ErrRejected
				}
				return Identity{Subject: "user", Device: "one", Line: "line", Expires: time.Now().Add(expiry)}, nil
			})
			done <- e
		}()
		c, err := Dial(ctx, addr, "test.invalid", roots, []byte(grant), k)
		if c != nil {
			defer c.CloseWithError(0, "done")
		}
		serverErr := <-done
		if success && (err != nil || serverErr != nil) {
			t.Fatalf("client %v server %v", err, serverErr)
		}
		if !success && (err == nil || !errors.Is(serverErr, ErrRejected)) {
			t.Fatalf("bad request not rejected: client %v server %v", err, serverErr)
		}
	}
	t.Run("bound_device", func(t *testing.T) { check(t, signer, "valid", time.Minute, true) })
	t.Run("same_signature_new_connection", func(t *testing.T) { check(t, signer, "valid", time.Minute, false) })
	t.Run("copied_grant", func(t *testing.T) { check(t, &testKey{k: thief}, "valid", time.Minute, false) })
	t.Run("expired", func(t *testing.T) { check(t, &testKey{k: device}, "valid", -time.Second, false) })
	t.Run("invalid_grant", func(t *testing.T) { check(t, &testKey{k: device}, "wrong", time.Minute, false) })
	t.Run("untrusted_peer", func(t *testing.T) {
		k := &testKey{k: device}
		if _, e := Dial(ctx, addr, "other.invalid", roots, []byte("valid"), k); e == nil || k.replay != nil {
			t.Fatal("untrusted peer reached signer")
		}
	})
}
func FuzzFrame(f *testing.F) {
	f.Add([]byte{0, 1, 2})
	f.Add([]byte{0xff, 0xff})
	f.Add([]byte{0, 0})
	f.Fuzz(func(t *testing.T, b []byte) {
		data, e := get(bytes.NewReader(b), maxGrant)
		if e != nil {
			return
		}
		if len(data) < 1 || len(data) > maxGrant {
			t.Fatal("size bound")
		}
		var buf bytes.Buffer
		if e := put(&buf, data, maxGrant); e != nil || !bytes.HasPrefix(b, buf.Bytes()) {
			t.Fatal("frame mismatch")
		}
	})
}
