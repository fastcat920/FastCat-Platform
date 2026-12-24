package protocol

import (
	"context"
	"crypto/x509"
	"errors"
	"github.com/quic-go/quic-go"
	"net"
)

// AuthenticatePeer proves device possession on an existing, verified connection.
// Reusing this connection keeps the checked IP pinned across DNS changes.
func AuthenticatePeer(ctx context.Context, c *quic.Conn, token []byte, signer Signer) error {
	if ctx == nil || c == nil || signer == nil || len(token) == 0 || len(token) > maxGrant {
		return ErrFrame
	}
	pub, err := signer.PublicKey()
	if err != nil {
		return err
	}
	return authenticate(ctx, c, token, pub, signer)
}

// CheckError exposes only a small vocabulary, never peer addresses or raw errors.
func CheckError(e error) string {
	if e == nil {
		return "ok"
	}
	var dns *net.DNSError
	var neterr net.Error
	var cert x509.CertificateInvalidError
	var host x509.HostnameError
	var ca x509.UnknownAuthorityError
	switch {
	case errors.As(e, &dns):
		return "dns"
	case errors.As(e, &cert) || errors.As(e, &ca) || errors.As(e, &host):
		return "certificate"
	case errors.Is(e, context.DeadlineExceeded) || errors.As(e, &neterr) && neterr.Timeout():
		return "timeout"
	case errors.Is(e, ErrNoEndpoint):
		return "address"
	default:
		return "unreachable"
	}
}
