package service

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/client"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

type Credentials struct {
	Base string       `json:"base"`
	Host api.Identity `json:"host"`
	Key  []byte       `json:"key_pkcs8"`
}

func Bind(ctx context.Context, remote client.Client, dir, token string) error {
	return bindIdentity(ctx, remote, dir, token, "")
}
func bindIdentity(ctx context.Context, remote client.Client, dir, token, serviceID string) error {
	if dir == "" || token == "" && serviceID == "" {
		return ErrConfig
	}
	if e := os.MkdirAll(dir, 0700); e != nil {
		return e
	}
	f, e := os.OpenFile(filepath.Join(dir, "identity.json"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	ok := false
	defer func() {
		_ = f.Close()
		if !ok {
			_ = os.Remove(f.Name())
		}
	}()
	key, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if e != nil {
		return e
	}
	csr, e := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{}, key)
	if e != nil {
		return e
	}
	c := Credentials{Base: remote.Base}
	c.Key, e = x509.MarshalPKCS8PrivateKey(key)
	if e != nil {
		return e
	}
	if serviceID != "" {
		e = remote.Do(ctx, "POST", "/v1/agent/service-identity", api.ServiceClaim{ID: serviceID, CSR: csr}, &c.Host)
	} else {
		e = remote.Do(ctx, "POST", "/v1/enroll", api.Redeem{Token: token, CSR: csr}, &c.Host)
	}
	if e != nil {
		return e
	}
	if _, e = c.Runtime(dir, remote.HTTP); e != nil {
		return e
	}
	if e = json.NewEncoder(f).Encode(c); e != nil {
		return e
	}
	if e = f.Sync(); e != nil {
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	ok = true
	return nil
}
func Load(dir string) (Credentials, error) {
	var c Credentials
	name := filepath.Join(dir, "identity.json")
	fi, e := os.Lstat(name)
	if e != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0077 != 0 {
		return c, ErrConfig
	}
	b, e := os.ReadFile(name)
	if e != nil {
		return c, e
	}
	if e = json.Unmarshal(b, &c); e != nil {
		return c, e
	}
	return c, nil
}
func (c Credentials) Runtime(dir string, transport *http.Client) (*Host, error) {
	return c.runtime(dir, transport, false)
}
func (c Credentials) runtime(dir string, transport *http.Client, renewOnly bool) (*Host, error) {
	k, e := x509.ParsePKCS8PrivateKey(c.Key)
	if e != nil {
		return nil, ErrConfig
	}
	key, ok := k.(*ecdsa.PrivateKey)
	if !ok {
		return nil, ErrConfig
	}
	a := c.Host
	if len(a.Secret) < 32 || len(a.GrantKey) != ed25519.PublicKeySize {
		return nil, ErrConfig
	}
	root, e := x509.ParseCertificate(a.Root)
	if e != nil || !root.IsCA {
		return nil, ErrConfig
	}
	leaf, e := x509.ParseCertificate(a.Leaf)
	if e != nil || !key.PublicKey.Equal(leaf.PublicKey) {
		return nil, ErrConfig
	}
	roots := x509.NewCertPool()
	roots.AddCert(root)
	at := time.Now()
	if renewOnly && at.After(leaf.NotAfter) {
		if at.After(root.NotAfter) || at.Before(root.NotBefore) || !leaf.NotBefore.Before(leaf.NotAfter) {
			return nil, ErrConfig
		}
		// Verify the old chain and the local key at the end of the leaf's
		// lifetime. This path never supplies a TLS certificate to a listener.
		at = leaf.NotAfter.Add(-time.Second)
	}
	if _, e = leaf.Verify(x509.VerifyOptions{Roots: roots, CurrentTime: at, DNSName: api.AgentName(a.ID, a.Role)}); e != nil {
		return nil, e
	}
	remote := client.Client{Base: c.Base, HTTP: transport, Token: a.Secret, Agent: a.ID}
	if renewOnly {
		return &Host{Remote: remote}, nil
	}
	return &Host{Remote: remote, Public: a.GrantKey, Cert: tls.Certificate{Certificate: [][]byte{a.Leaf}, PrivateKey: key, Leaf: leaf}, Roots: roots, Role: a.Role, StateDir: dir}, nil
}
func (c Credentials) Renew(ctx context.Context, dir string, transport *http.Client) error {
	h, e := c.runtime(dir, transport, true)
	if e != nil {
		return e
	}
	key, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if e != nil {
		return e
	}
	csr, e := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{}, key)
	if e != nil {
		return e
	}
	var result api.Identity
	if e = h.Remote.Do(ctx, "POST", "/v1/agent/renew", api.Redeem{CSR: csr}, &result); e != nil {
		return e
	}
	if result.ID != c.Host.ID || result.Role != c.Host.Role || !bytes.Equal(result.Root, c.Host.Root) || !bytes.Equal(result.GrantKey, c.Host.GrantKey) {
		return errors.New("renewal identity mismatch")
	}
	c.Host.Leaf = result.Leaf
	c.Key, e = x509.MarshalPKCS8PrivateKey(key)
	if e != nil {
		return e
	}
	if _, e = c.Runtime(dir, transport); e != nil {
		return e
	}
	f, e := os.CreateTemp(dir, ".renew-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	e = json.NewEncoder(f).Encode(c)
	if e == nil {
		e = f.Sync()
	}
	if ce := f.Close(); e != nil || ce != nil {
		return errors.Join(e, ce)
	}
	return os.Rename(f.Name(), filepath.Join(dir, "identity.json"))
}

// ready never starts a listener with an expired certificate. After a long
// outage the still-enrolled Agent may only use its HTTPS enrollment secret
// to request a fresh identity. The panel checks revocation and enabled state.
func (c *Credentials) ready(ctx context.Context, dir string, transport *http.Client) (*Host, error) {
	h, err := c.Runtime(dir, transport)
	var invalid x509.CertificateInvalidError
	if !errors.As(err, &invalid) || invalid.Reason != x509.Expired || invalid.Cert == nil || !time.Now().After(invalid.Cert.NotAfter) {
		return h, err
	}
	if err = c.Renew(ctx, dir, transport); err != nil {
		return nil, err
	}
	updated, err := Load(dir)
	if err != nil {
		return nil, err
	}
	if updated.Base != c.Base || updated.Host.ID != c.Host.ID || updated.Host.Role != c.Host.Role || !bytes.Equal(updated.Host.Root, c.Host.Root) || !bytes.Equal(updated.Host.GrantKey, c.Host.GrantKey) {
		return nil, ErrConfig
	}
	*c = updated
	return c.Runtime(dir, transport)
}

// RunManaged periodically refreshes the host identity before expiry.
func RunManaged(ctx context.Context, dir string) error {
	for {
		c, e := Load(dir)
		if e != nil {
			return e
		}
		h, e := c.ready(ctx, dir, nil)
		if e != nil {
			return e
		}
		s := &Supervisor{Host: h}
		stopAt := time.Until(h.Cert.Leaf.NotAfter.Add(-7 * 24 * time.Hour))
		if stopAt <= 0 {
			if e = c.Renew(ctx, dir, nil); e == nil {
				continue
			}
			stopAt = min(time.Hour, time.Until(h.Cert.Leaf.NotAfter))
		}
		child, cancel := context.WithTimeout(ctx, stopAt)
		if h.Role == "host" {
			e = (&Machine{Host: h, MaintenanceDir: "/opt/fastcat"}).Run(child)
		} else {
			e = s.Run(child)
		}
		cancel()
		if ctx.Err() != nil || e != nil {
			return e
		}
	}
}
