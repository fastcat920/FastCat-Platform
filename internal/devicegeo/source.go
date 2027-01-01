// Package devicegeo resolves only the network observed at the first trusted
// control-plane ingress. No request address is sent to a geolocation provider.
package devicegeo

import (
	"errors"
	"net/http"
	"net/netip"
	"strings"
)

type Proxies []netip.Prefix

func Trusted(raw string) (Proxies, error) {
	var out Proxies
	if raw == "" {
		return nil, nil
	}
	for _, s := range strings.Split(raw, ",") {
		p, e := netip.ParsePrefix(strings.TrimSpace(s))
		if e != nil || p.Bits() == 0 || p.Addr().Is4In6() {
			return nil, errors.New("invalid trusted device proxy CIDR")
		}
		out = append(out, p.Masked())
	}
	return out, nil
}
func (p Proxies) trusted(ip netip.Addr) bool {
	for _, cidr := range p {
		if cidr.Contains(ip) {
			return true
		}
	}
	return false
}

var special = []netip.Prefix{
	netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"), netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"), netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("3fff::/20"), netip.MustParsePrefix("2001:2::/48"),
	netip.MustParsePrefix("::/96"), netip.MustParsePrefix("64:ff9b::/96"),
}

func Public(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.Zone() != "" {
		return false
	}
	for _, cidr := range special {
		if cidr.Contains(ip) {
			return false
		}
	}
	return true
}

// Resolve XFF from the nearest trusted peer outwards, stopping at the first
// untrusted hop. A private/invalid hop must never reveal an earlier claim.
func (p Proxies) Source(r *http.Request) netip.Addr {
	remote, e := netip.ParseAddrPort(r.RemoteAddr)
	if e != nil {
		return netip.Addr{}
	}
	ip := remote.Addr().Unmap()
	if p.trusted(ip) {
		values := r.Header.Values("X-Forwarded-For")
		if len(values) != 1 || len(values[0]) > 1024 {
			return netip.Addr{}
		}
		chain := strings.Split(values[0], ",")
		for i := len(chain) - 1; i >= 0 && p.trusted(ip); i-- {
			ip, e = netip.ParseAddr(strings.TrimSpace(chain[i]))
			if e != nil {
				return netip.Addr{}
			}
			ip = ip.Unmap()
		}
		if p.trusted(ip) {
			return netip.Addr{}
		}
	}
	if !Public(ip) {
		return netip.Addr{}
	}
	return ip
}
