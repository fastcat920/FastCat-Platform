package protocol

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/netip"
	"time"

	"fastcat.local/platform/internal/racing"
	"github.com/quic-go/quic-go"
)

var ErrNoEndpoint = errors.New("no eligible address")

// Interleave address families. Only race a small number of distinct literal
// endpoints. The resolver cannot substitute a different IP after validation.
func endpoints(ips []netip.Addr, port string, allowed func(netip.Addr) bool) []string {
	var addresses [2][]netip.Addr
	first := -1
	seen := map[netip.Addr]bool{}
	for _, raw := range ips {
		ip := raw.Unmap()
		if !ip.IsValid() || seen[ip] || allowed != nil && !allowed(ip) {
			continue
		}
		family := 0
		if ip.Is6() {
			family = 1
		}
		if len(addresses[family]) >= 4 {
			continue
		}
		if first < 0 {
			first = family
		}
		addresses[family] = append(addresses[family], ip)
		seen[ip] = true
	}
	var result []string
	for i := 0; first >= 0 && i < 4 && len(result) < 4; i++ {
		for _, family := range []int{first, 1 - first} {
			if len(result) < 4 && len(addresses[family]) > i {
				result = append(result, net.JoinHostPort(addresses[family][i].String(), port))
			}
		}
	}
	return result
}

// ProbeLocal uses a caller-owned socket to identify the self-check mapping.
func ProbeLocal(ctx context.Context, pc net.PacketConn, addr *net.UDPAddr, name string, roots *x509.CertPool) error {
	tr := quic.Transport{Conn: pc}
	defer tr.Close()
	c, err := tr.Dial(ctx, addr, &tls.Config{ServerName: name, RootCAs: roots, MinVersion: tls.VersionTLS13, NextProtos: []string{ALPN}}, config())
	if err != nil {
		return err
	}
	return c.CloseWithError(0, "health")
}

// DialPeer performs a transport handshake. Clients authenticate the winner separately.
func DialPeer(ctx context.Context, addr, serverName string, roots *x509.CertPool, allow func(netip.Addr) bool) (*quic.Conn, error) {
	if ctx == nil || serverName == "" {
		return nil, ErrFrame
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	if host == "" {
		return nil, ErrNoEndpoint
	}
	var ips []netip.Addr
	if ip, err := netip.ParseAddr(host); err == nil {
		ips = []netip.Addr{ip}
	} else {
		resolved, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		if err != nil {
			return nil, err
		}
		ips = resolved
	}
	addrs := endpoints(ips, port, allow)
	if len(addrs) == 0 {
		return nil, ErrNoEndpoint
	}
	return racing.First(ctx, addrs, 180*time.Millisecond, func(ctx context.Context, target string) (*quic.Conn, error) {
		// QUIC PING/ACK validates a quiet path without opening a billable
		// stream or sending application data to a third-party probe target.
		settings := config()
		settings.KeepAlivePeriod = 5 * time.Second
		settings.MaxIdleTimeout = 15 * time.Second
		return quic.DialAddr(ctx, target, &tls.Config{ServerName: serverName, RootCAs: roots, MinVersion: tls.VersionTLS13, NextProtos: []string{ALPN}}, settings)
	}, func(c *quic.Conn) { _ = c.CloseWithError(0, "unused") })
}
