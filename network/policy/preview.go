package policy

import (
	"net/netip"
	"slices"
	"strings"
)

// Preview is a dry run. It only uses the supplied host and optional resolved
// IP. It must never invoke the server resolver, load remote data or dial an
// outlet. Report uncertainty rather than guessing an address or a Geo match.
type Preview struct {
	Action   string `json:"action"`
	Priority int    `json:"priority"`
	Resolver int    `json:"resolver"`
	Depends  string `json:"depends"`
}

func Simulate(config Config, network, target, resolved string, port uint16) (Preview, error) {
	var out Preview
	if port == 0 || network != "tcp" && network != "udp" {
		return out, ErrPolicy
	}
	ip, err := netip.ParseAddr(target)
	host := ""
	if err == nil {
		if resolved != "" || ip.Zone() != "" {
			return out, ErrPolicy
		}
	} else {
		host, err = domain(target)
		if err != nil {
			return out, err
		}
		if resolved != "" {
			ip, err = netip.ParseAddr(resolved)
			if err != nil || ip.Zone() != "" {
				return out, ErrPolicy
			}
		}
	}
	ip = ip.Unmap()
	// The stored policy was already validated. Replace physical outlet handles
	// with a symbolic target so the preview does not require a live machine.
	c := config
	c.Rules = slices.Clone(c.Rules)
	replace := func(v string) string {
		if strings.HasPrefix(v, "exit:") || strings.HasPrefix(v, "pool:") {
			return "proxy:preview"
		}
		return v
	}
	c.Default = replace(c.Default)
	for i := range c.Rules {
		c.Rules[i].Action = replace(c.Rules[i].Action)
	}
	e, err := New(c, nil, nil)
	if err != nil {
		return out, err
	}
	if ip.IsValid() && !e.allowed(ip) {
		out.Depends = "address"
		out.Action = "deny"
		return out, nil
	}
	decision := e.decision(network, host, ip, port)
	// A prior unknown rule takes precedence over a later, known match.
	for _, r := range e.rules {
		if r.dns != nil {
			if host != "" && out.Resolver == 0 {
				if r.geoKey != "" {
					out.Depends = "geo"
					out.Priority = r.Priority
					return out, nil
				}
				if r.matches(host) {
					out.Resolver = r.Priority
				}
			}
			continue
		}
		if decision.Priority != 0 && r.Priority > decision.Priority || r.Network != "" && network != r.Network || r.From > 0 && (port < r.From || port > r.To) {
			continue
		}
		if r.Domain != "" && (host == "" || (!strings.HasPrefix(r.geoKey, "geosite:") && !r.matches(host))) {
			continue
		}
		if r.prefix.IsValid() && ip.IsValid() && !r.prefix.Contains(ip) {
			continue
		}
		if r.geoKey != "" {
			out.Depends = "geo"
			out.Priority = r.Priority
			return out, nil
		}
		if r.prefix.IsValid() && !ip.IsValid() {
			out.Depends = "ip"
			out.Priority = r.Priority
			return out, nil
		}
	}
	out.Action = config.Default
	out.Priority = decision.Priority
	for _, r := range config.Rules {
		if r.Priority == decision.Priority {
			out.Action = r.Action
			break
		}
	}
	return out, nil
}
