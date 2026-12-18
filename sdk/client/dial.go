package client

import (
	"context"
	"crypto/x509"

	"fastcat.local/platform/api"

	"github.com/quic-go/quic-go"
)

func (c Client) Connect(ctx context.Context, line api.Line, roots *x509.CertPool) (*quic.Conn, error) {
	sel, _, err := c.openLine(ctx, line, roots, "")
	if err != nil {
		return nil, err
	}
	return sel.Conn, nil
}
