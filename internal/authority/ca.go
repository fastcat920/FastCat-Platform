// Package authority issues short-lived certificates exclusively for internal
// FastCat hosts. It is separate from the signer used for connection grants.
package authority

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"math/big"
	"time"

	"fastcat.local/platform/api"
)

type CA struct {
	Root *x509.Certificate
	key  ed25519.PrivateKey
}

var ErrIdentity = errors.New("invalid host identity")

func New(seed []byte) (*CA, error) {
	if len(seed) != ed25519.SeedSize {
		return nil, ErrIdentity
	}
	k := ed25519.NewKeyFromSeed(seed)
	template := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "FastCat private host root v1"},
		NotBefore: time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC), NotAfter: time.Date(2045, 1, 1, 0, 0, 0, 0, time.UTC),
		IsCA: true, BasicConstraintsValid: true, MaxPathLenZero: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign}
	raw, e := x509.CreateCertificate(rand.Reader, template, template, k.Public(), k)
	if e != nil {
		return nil, e
	}
	cert, e := x509.ParseCertificate(raw)
	if e != nil {
		return nil, e
	}
	return &CA{Root: cert, key: k}, nil
}
func (c *CA) Issue(id, role string, csr []byte) ([]byte, error) {
	req, e := x509.ParseCertificateRequest(csr)
	if e != nil || req.CheckSignature() != nil {
		return nil, ErrIdentity
	}
	key, ok := req.PublicKey.(*ecdsa.PublicKey)
	if !ok || key.Curve != elliptic.P256() {
		return nil, ErrIdentity
	}
	serial, e := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if e != nil {
		return nil, e
	}
	now := time.Now()
	template := &x509.Certificate{SerialNumber: serial, DNSNames: []string{api.AgentName(id, role)}, NotBefore: now.Add(-time.Minute),
		NotAfter: now.Add(30 * 24 * time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth}}
	return x509.CreateCertificate(rand.Reader, template, c.Root, key, c.key)
}
