package terminal

import (
	"context"
	"net/netip"
	"strings"

	"fastcat.local/platform/internal/uplink"
	"fastcat.local/platform/network/packet"
	"fastcat.local/platform/network/protocol"
	"fastcat.local/platform/sdk/client"
	"golang.org/x/sync/singleflight"
)

// Editor defaults are never installed simply by opening a page. Existing
// installations with a main resolver but no proxy-specific list keep using
// the network's normal resolver for physical entries.
func (t toolSettings) dnsPreferences(reset bool) map[string]any {
	if reset {
		t = toolSettings{}
	}
	if t.DNS == "" {
		t.DNSDisabled = true
		t.DNS = "https://doh.pub/dns-query,https://dns.alidns.com/dns-query"
		t.ProxyDNS = "https://dns.alidns.com/dns-query,https://doh.pub/dns-query"
		t.Bootstrap = "223.5.5.5,119.29.29.29,180.76.76.76,1.1.1.1"
		t.Fallback = "tls://8.8.4.4,tls://1.1.1.1"
	}
	if t.DNSMode == "" {
		t.DNSMode = "fake-ip"
	}
	return map[string]any{
		"dnsDisabled": t.DNSDisabled, "noIPv6": t.NoIPv6, "noAAAA": t.NoAAAA, "dnsMode": t.DNSMode,
		"dns": t.DNS, "proxyDNS": t.ProxyDNS, "bootstrap": t.Bootstrap, "fallback": t.Fallback,
	}
}

func (t toolSettings) sameDNS(v toolSettings) bool {
	return t.DNS == v.DNS && t.DNSMode == v.DNSMode && t.ProxyDNS == v.ProxyDNS &&
		t.Bootstrap == v.Bootstrap && t.Fallback == v.Fallback && t.DNSDisabled == v.DNSDisabled && t.NoIPv6 == v.NoIPv6 && t.NoAAAA == v.NoAAAA
}
func (t *toolSettings) normalizeDNS() error {
	if t.DNSMode != "" && t.DNSMode != "fake-ip" && t.DNSMode != "redir-host" {
		return invalid
	}
	for _, field := range []*string{&t.DNS, &t.ProxyDNS, &t.Bootstrap, &t.Fallback} {
		v, err := resolverList(*field, t.NoIPv6, field == &t.Bootstrap)
		if err != nil {
			return err
		}
		*field = v
	}
	if t.DNS == "" {
		if t.ProxyDNS != "" || t.Bootstrap != "" || t.Fallback != "" || t.DNSMode != "" && !t.DNSDisabled {
			return invalid
		}
		t.DNSDisabled = false
		t.DNSMode = ""
	}
	return nil
}

var carrierNet = netip.MustParsePrefix("100.64.0.0/10")
var syntheticNet = netip.MustParsePrefix("198.18.0.0/15")

func publicResolverIP(ip netip.Addr) bool {
	return ip.Zone() == "" && ip.IsGlobalUnicast() && !ip.Is4In6() && !ip.IsPrivate() && !carrierNet.Contains(ip) && !syntheticNet.Contains(ip)
}

// No application lookups go to the entry resolvers. Use an immutable,
// per-profile resolver and the protected physical uplink before FCP exists.
func (t toolSettings) entryLookup() protocol.EntryLookup {
	if t.DNSDisabled || t.DNS == "" || t.ProxyDNS == "" {
		return nil
	}
	r := toolSettings{DNS: t.ProxyDNS, Bootstrap: t.Bootstrap, NoIPv6: t.NoIPv6, NoAAAA: t.NoAAAA}
	lookup := r.coalesced(uplink.Dial)
	return func(ctx context.Context, host string) ([]netip.Addr, error) { return lookup(ctx, host, "ip") }
}

func (t toolSettings) realLookup(live *client.Connection) packet.Lookup {
	if t.DNSDisabled || t.DNS == "" || t.DNSMode != "redir-host" {
		return nil
	}
	lookup := t.coalesced(viaTunnel(live))
	return func(ctx context.Context, host string, v6 bool) ([]netip.Addr, error) {
		family := "ip4"
		if v6 {
			family = "ip6"
		}
		return lookup(ctx, host, family)
	}
}

// Queries share work only while in flight. A cancelled leader must not
// cancel unrelated VPN flows waiting for the same name and family.
func (t toolSettings) coalesced(dial dnsDial) func(context.Context, string, string) ([]netip.Addr, error) {
	var g singleflight.Group
	return func(ctx context.Context, host, family string) ([]netip.Addr, error) {
		key := family + "/" + strings.TrimSuffix(strings.ToLower(host), ".")
		for ctx.Err() == nil {
			ch := g.DoChan(key, func() (any, error) { return t.resolveIPs(ctx, dial, host, family) })
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case r := <-ch:
				if r.Shared && (r.Err == context.Canceled || r.Err == context.DeadlineExceeded) {
					continue
				}
				if r.Err != nil {
					return nil, r.Err
				}
				return r.Val.([]netip.Addr), nil
			}
		}
		return nil, ctx.Err()
	}
}
