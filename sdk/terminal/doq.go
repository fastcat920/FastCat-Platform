package terminal

import (
	"context"
	"crypto/tls"
	"encoding/binary"
	"io"
	"net"

	"fastcat.local/platform/network/protocol"
	"github.com/quic-go/quic-go"
)

// One FCP UDP stream is already connected to a single resolver. This adapter
// never opens a local socket. The address is only a transport peer label.
// Uplink UDP is already connected and carries native datagrams. FCP
// presents the same datagrams in a length-prefixed stream.
type connectedDNSUDP struct{ net.Conn }

func (c connectedDNSUDP) ReadFrom(b []byte) (int, net.Addr, error) {
	n, e := c.Read(b)
	return n, c.RemoteAddr(), e
}
func (c connectedDNSUDP) WriteTo(b []byte, _ net.Addr) (int, error) { return c.Write(b) }

type resolverPackets struct {
	net.Conn
	peer net.Addr
}

func (p resolverPackets) ReadFrom(b []byte) (int, net.Addr, error) {
	n, err := protocol.ReadPacket(p.Conn, b)
	return n, p.peer, err
}
func (p resolverPackets) WriteTo(b []byte, _ net.Addr) (int, error) {
	if err := protocol.WritePacket(p.Conn, b); err != nil {
		return 0, err
	}
	return len(b), nil
}
func (p resolverPackets) LocalAddr() net.Addr { return &net.UDPAddr{IP: net.IPv4zero} }

// One RFC 9250 query per bidirectional stream. Preserve the Go resolver's
// original ID locally, and require a zero ID on the DoQ connection.
func serveDoQ(ctx context.Context, local, remote net.Conn, config *tls.Config) {
	defer local.Close()
	defer remote.Close()
	stop := context.AfterFunc(ctx, func() { local.Close(); remote.Close() })
	defer stop()
	peer := remote.RemoteAddr()
	var pc net.PacketConn = resolverPackets{remote, peer}
	if _, ok := remote.(net.PacketConn); ok {
		pc = connectedDNSUDP{remote}
	}
	transport := quic.Transport{Conn: pc}
	defer transport.Close()
	conn, err := transport.Dial(ctx, peer, config, &quic.Config{DisablePathMTUDiscovery: true})
	if err != nil {
		return
	}
	defer conn.CloseWithError(0, "")
	stream, err := conn.OpenStreamSync(ctx)
	if err != nil {
		return
	}
	if deadline, ok := ctx.Deadline(); ok {
		stream.SetDeadline(deadline)
	}
	var h [2]byte
	if _, err = io.ReadFull(local, h[:]); err != nil {
		return
	}
	n := binary.BigEndian.Uint16(h[:])
	if n < 12 || n > 4096 {
		return
	}
	query := make([]byte, n)
	if _, err = io.ReadFull(local, query); err != nil {
		return
	}
	id := binary.BigEndian.Uint16(query)
	binary.BigEndian.PutUint16(query, 0)
	if _, err = stream.Write(append(h[:], query...)); err != nil {
		return
	}
	if stream.Close() != nil {
		return
	}
	response, err := io.ReadAll(io.LimitReader(stream, 65538))
	if err != nil || len(response) < 14 || int(binary.BigEndian.Uint16(response))+2 != len(response) || binary.BigEndian.Uint16(response[2:]) != 0 {
		return
	}
	binary.BigEndian.PutUint16(response[2:], id)
	_, _ = local.Write(response)
}
