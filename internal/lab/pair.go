package lab

import (
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"strings"
)

// PairConfig is a disposable fixture for private, time-limited test deployments.
type PairConfig struct {
	Base, Email, Password, Target string
	DER                           []byte
}

func (p PairConfig) Encode() string {
	b, _ := json.Marshal(p)
	return "PAIR." + base64.RawURLEncoding.EncodeToString(b)
}
func DecodePair(data string) (PairConfig, *x509.CertPool, error) {
	var p PairConfig
	invalid := errors.New("invalid pair fixture")
	if !strings.HasPrefix(data, "PAIR.") || len(data) > 4096 {
		return p, nil, invalid
	}
	b, e := base64.RawURLEncoding.DecodeString(data[5:])
	if e != nil || json.Unmarshal(b, &p) != nil {
		return p, nil, invalid
	}
	u, e := url.Parse(p.Base)
	h, _, err := net.SplitHostPort(p.Target)
	if e != nil || u.Scheme != "https" || !allowedIP(u.Hostname()) || err != nil || !net.ParseIP(h).IsLoopback() || !strings.HasSuffix(p.Email, "@example.invalid") {
		return p, nil, invalid
	}
	cert, e := x509.ParseCertificate(p.DER)
	if e != nil {
		return p, nil, invalid
	}
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	return p, roots, nil
}
