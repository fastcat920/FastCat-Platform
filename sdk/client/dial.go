package client

import (
	"context"
	"crypto/x509"

	"fastcat.local/platform/api"
	"fastcat.local/platform/network/protocol"
	"github.com/quic-go/quic-go"
)

func (c Client) Connect(ctx context.Context, line api.Line, roots *x509.CertPool) (*quic.Conn, error) {
	grant, e := c.Grant(ctx, line.ID)
	if e != nil {
		return nil, e
	}
	return protocol.Dial(ctx, line.Address, line.ServerName, roots, grant.Token, c.Key)
}
