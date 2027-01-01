package protocol

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/netip"
	"time"

	"fastcat.local/platform/internal/membudget"
	"fastcat.local/platform/internal/racing"
	"fastcat.local/platform/internal/uplink"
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

// EntryLookup is limited to physical peer host names. The original address
// still selects the signed grant and ServerName still authenticates the peer.
type EntryLookup func(context.Context, string) ([]netip.Addr, error)
type entryLookupKey struct{}

func WithEntryLookup(ctx context.Context, lookup EntryLookup) context.Context {
	if lookup == nil {
		return ctx
	}
	return context.WithValue(ctx, entryLookupKey{}, lookup)
}
func entryAddresses(ctx context.Context, host string) ([]netip.Addr, error) {
	if lookup, ok := ctx.Value(entryLookupKey{}).(EntryLookup); ok {
		return lookup(ctx, host)
	}
	return uplink.Resolver().LookupNetIP(ctx, "ip", host)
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
		start := time.Now()
		resolved, err := entryAddresses(ctx, host)
		recordStage(ctx, "entryDNS", start, err)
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
		// Keep existing credit and normal bandwidth-delay growth. Under memory
		// pressure withhold only additional receive credit, never close a stream.
		settings.AllowConnectionWindowIncrease = func(_ *quic.Conn, delta uint64) bool { return !membudget.Pressure(delta) }
		settings.KeepAlivePeriod = 5 * time.Second
		settings.MaxIdleTimeout = 15 * time.Second
		cfg := &tls.Config{ServerName: serverName, RootCAs: roots, MinVersion: tls.VersionTLS13, NextProtos: []string{ALPN}}
		addr, err := netip.ParseAddrPort(target)
		if err != nil {
			return nil, err
		}
		pc, err := uplink.Packet(ctx, addr.Addr().Is6())
		if err != nil {
			return nil, err
		}
		if pc == nil {
			return quic.DialAddr(ctx, target, cfg, settings)
		}
		conn, err := quic.Dial(ctx, pc, net.UDPAddrFromAddrPort(addr), cfg, settings)
		if err != nil {
			pc.Close()
			return nil, err
		}
		context.AfterFunc(conn.Context(), func() { pc.Close() })
		return conn, nil
	}, func(c *quic.Conn) { _ = c.CloseWithError(0, "unused") })
}
