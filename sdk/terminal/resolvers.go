package terminal

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fastcat.local/platform/network/packet"
	"fastcat.local/platform/sdk/client"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type resolverEndpoint struct {
	address, name, url string
	secure, udp, doq   bool
}

func parseResolver(raw string, no6 bool) (resolverEndpoint, error) {
	raw = strings.TrimSpace(raw)
	var r resolverEndpoint
	if len(raw) > 512 {
		return r, invalid
	}
	host, port := raw, "53"
	if strings.Contains(raw, "://") {
		u, e := url.Parse(raw)
		if e != nil || u.User != nil || u.Fragment != "" || u.RawQuery != "" || u.ForceQuery || strings.HasSuffix(u.Host, ":") {
			return r, invalid
		}
		host = u.Hostname()
		switch u.Scheme {
		case "udp", "tcp":
			if u.Path != "" || net.ParseIP(host) == nil {
				return r, invalid
			}
			r.udp = u.Scheme == "udp"
		case "quic", "tls":
			if u.Path != "" {
				return r, invalid
			}
			r.secure = true
			r.doq = u.Scheme == "quic"
			r.udp = r.doq
			port = "853"
		case "https":
			if u.Path == "" {
				u.Path = "/dns-query"
			}
			r.url = u.String()
			port = "443"
		default:
			return r, invalid
		}
		if u.Port() != "" {
			n, e := strconv.Atoi(u.Port())
			if e != nil || n <= 0 || n > 65535 {
				return r, invalid
			}
			port = strconv.Itoa(n)
		}
	} else if a, e := netip.ParseAddrPort(raw); e == nil {
		if a.Port() == 0 {
			return r, invalid
		}
		host = a.Addr().String()
		port = strconv.Itoa(int(a.Port()))
	}
	if ip, e := netip.ParseAddr(host); e == nil {
		if !publicResolverIP(ip) || no6 && ip.Is6() {
			return r, invalid
		}
	} else if (!r.secure && r.url == "") || destination(host) == "" || strings.Contains(host, "/") {
		return r, invalid
	}
	r.name = host
	r.address = net.JoinHostPort(host, port)
	return r, nil
}

func resolverList(raw string, no6, bootstrap bool) (string, error) {
	var servers []string
	for _, line := range strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == '\n' || r == '\r' }) {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		endpoint, err := parseResolver(line, no6)
		if err != nil || len(servers) >= 4 || bootstrap && net.ParseIP(endpoint.name) == nil {
			return "", invalid
		}
		servers = append(servers, line)
	}
	if len(servers) == 0 && strings.TrimSpace(raw) != "" {
		return "", invalid
	}
	return strings.Join(servers, ","), nil
}

func (t toolSettings) lookup(ctx context.Context, live *client.Connection, host string) (string, error) {
	ips, err := t.resolveIPs(ctx, viaTunnel(live), host, "ip")
	if err != nil {
		return "", err
	}
	return ips[0].String(), nil
}

type dnsDial func(context.Context, string, string) (net.Conn, error)

func viaTunnel(live *client.Connection) dnsDial {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		if live == nil {
			return nil, invalid
		}
		stream, err := live.Open(ctx, network, address)
		if err != nil {
			return nil, err
		}
		return tunnel{packet.Stream{TrackedStream: stream}}, nil
	}
}
func (t toolSettings) resolveIPs(ctx context.Context, open dnsDial, host, family string) ([]netip.Addr, error) {
	if t.NoIPv6 || t.NoAAAA {
		if family == "ip6" {
			return nil, invalid
		}
		family = "ip4"
	}
	var lastError error

	servers := strings.Split(t.DNS, ",")
	if t.Fallback != "" {
		servers = append(servers, strings.Split(t.Fallback, ",")...)
	}
	for _, raw := range servers {
		r, e := parseResolver(raw, t.NoIPv6)
		if e != nil {
			return nil, invalid
		}
		call, cancel := context.WithTimeout(ctx, 3500*time.Millisecond)
		resolver := net.Resolver{PreferGo: true, Dial: func(c context.Context, _, _ string) (net.Conn, error) {
			dial := func(d context.Context, _, _ string) (net.Conn, error) {
				addr := r.address
				if t.Bootstrap != "" && net.ParseIP(r.name) == nil {
					// Bootstrap only with IP endpoints, never via the device resolver.
					seed := toolSettings{DNS: t.Bootstrap, NoIPv6: t.NoIPv6, NoAAAA: t.NoAAAA}
					ip, err := seed.resolveIPs(d, open, r.name, "ip")
					if err != nil {
						return nil, err
					}
					_, port, _ := net.SplitHostPort(addr)
					addr = net.JoinHostPort(ip[0].String(), port)
				}
				network := "tcp"
				// Both FCP datagrams and the Go stream resolver use a
				// two-byte length prefix for plain DNS.
				if r.udp {
					network = "udp"
				}
				return open(d, network, addr)
			}
			if r.url != "" {
				tr := &http.Transport{DialContext: dial, DisableKeepAlives: true, DisableCompression: true, MaxResponseHeaderBytes: 16384, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}}
				a, b := net.Pipe()
				go serveDNSHTTPS(call, b, tr, r.url)
				return a, nil
			}
			conn, e := dial(c, "", "")
			if e != nil {
				return nil, e
			}
			if r.doq {
				a, b := net.Pipe()
				go serveDoQ(call, b, conn, &tls.Config{ServerName: r.name, MinVersion: tls.VersionTLS13, NextProtos: []string{"doq"}})
				return a, nil
			}
			if r.secure {
				return tls.Client(conn, &tls.Config{ServerName: r.name, MinVersion: tls.VersionTLS12}), nil
			}
			return conn, nil
		}}
		ips, err := resolver.LookupNetIP(call, family, strings.TrimSuffix(host, ".")+".")
		cancel()
		if err == nil {
			clean := ips[:0]
			for _, ip := range ips {
				ip = ip.Unmap()
				if publicResolverIP(ip) && (family == "ip" || (family == "ip4") == ip.Is4()) {
					clean = append(clean, ip)
				}
			}
			if len(clean) > 0 {
				return clean, nil
			}
			err = errors.New("no public DNS answer")
		}
		lastError = err
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	if lastError == nil {
		lastError = invalid
	}
	return nil, lastError
}

// Bridge the Go resolver's length-prefixed DNS stream to one RFC 8484
// exchange. RoundTrip uses only the authenticated tunnel, with no redirects.
func serveDNSHTTPS(ctx context.Context, c net.Conn, tr http.RoundTripper, endpoint string) {
	defer c.Close()
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	var h [2]byte
	if _, e := io.ReadFull(c, h[:]); e != nil {
		return
	}
	size := binary.BigEndian.Uint16(h[:])
	if size < 12 || size > 4096 {
		return
	}
	q := make([]byte, size)
	if _, e := io.ReadFull(c, q); e != nil {
		return
	}
	req, e := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(q))
	if e != nil {
		return
	}
	req.Header.Set("Content-Type", "application/dns-message")
	req.Header.Set("Accept", "application/dns-message")
	resp, e := tr.RoundTrip(req)
	if e != nil {
		return
	}
	defer resp.Body.Close()
	typ, _, e := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if e != nil || resp.StatusCode != 200 || typ != "application/dns-message" {
		return
	}
	body, e := io.ReadAll(io.LimitReader(resp.Body, 65536))
	if e != nil || len(body) < 12 || len(body) > 65535 {
		return
	}
	binary.BigEndian.PutUint16(h[:], uint16(len(body)))
	_, _ = c.Write(append(h[:], body...))
}
