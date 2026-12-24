package control

import (
	"crypto/sha256"
	"encoding/binary"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"fastcat.local/platform/api"
)

type routeEntry struct {
	Address  string `json:"address"`
	Weight   int    `json:"weight"`
	Strategy string `json:"strategy"`
	Active   *int64 `json:"active"`
	Domain   string `json:"domain"`
	Delivery string `json:"delivery"`
}

func prepareDelivery(q *request, in *api.RouteInput, line string) error {
	if in.Delivery == "" {
		if in.GTMDomain != "" || in.ManagedDNS {
			return bad
		}
		return nil
	}
	if in.Mode == "direct" || (in.Delivery != "gtm" && in.Delivery != "hybrid") {
		return bad
	}
	host := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(in.GTMDomain)), ".")
	if in.ManagedDNS {
		if q.zone == "" {
			return api.Error{Code: "gtm_disabled"}
		}
		host = line + "." + q.zone
	} else if q.zone != "" && (host == q.zone || strings.HasSuffix(host, "."+q.zone)) {
		return api.Error{Code: "gtm_reserved"}
	}
	if !validHostName(host) {
		return api.Error{Code: "gtm_domain"}
	}
	in.GTMDomain = host
	return nil
}

func validManagedAddress(host string) bool {
	ip, err := netip.ParseAddr(host)
	return err == nil && publicRouteIP(ip.Unmap())
}

// A DNS answer changes the address, never the transport port. Pick a
// common available UDP listener for every branch in each path variant.
func (r *routeBuild) assignDomainPort(in *api.RouteInput, members []api.FrontMember) error {
	for _, m := range members {
		host := r.hosts[m.Machine].address
		if host == in.GTMDomain || in.ManagedDNS && !validManagedAddress(host) {
			return api.Error{Code: "gtm_ip"}
		}
	}
	if in.Port != 0 {
		return nil
	}
	for port := 40501; port <= 49999; port++ {
		key := "udp/" + strconv.Itoa(port)
		if !slices.ContainsFunc(members, func(m api.FrontMember) bool { return r.hosts[m.Machine].ports[key] }) {
			in.Port = port
			return nil
		}
	}
	return api.Error{Code: "port_taken"}
}

// Break ties deterministically per device and logical line. A missing load
// sample is not an idle host: fall back to the configured distribution.
func entranceIndex(entries []routeEntry, key string) int {
	strategy := entries[0].Strategy
	if strategy != "weighted" && strategy != "least" {
		return 0
	}
	weighted := func(candidates []int) int {
		total := 0
		for _, i := range candidates {
			total += max(1, entries[i].Weight)
		}
		hash := sha256.Sum256([]byte(key))
		target := int(binary.BigEndian.Uint64(hash[:8]) % uint64(total))
		for _, i := range candidates {
			target -= max(1, entries[i].Weight)
			if target < 0 {
				return i
			}
		}
		return 0
	}
	least := strategy == "least" && !slices.ContainsFunc(entries, func(e routeEntry) bool { return e.Active == nil })
	var candidates []int
	for i, e := range entries {
		if least && len(candidates) > 0 {
			best := entries[candidates[0]]
			d := *e.Active*int64(best.Weight) - *best.Active*int64(e.Weight)
			if d > 0 {
				continue
			}
			if d < 0 {
				candidates = candidates[:0]
			}
		}
		candidates = append(candidates, i)
	}
	return weighted(candidates)
}

func assignEntrances(l *api.Line, device string, entries []routeEntry) {
	if len(entries) == 0 {
		return
	}
	first := entries[0]
	pick := entranceIndex(entries, device+"\x00"+l.ID)
	l.Address = entries[pick].Address
	l.Entrances = nil
	options := &api.Entrances{Race: first.Strategy == "auto" && first.Delivery == ""}
	if first.Domain != "" && first.Delivery != "" {
		_, port, _ := net.SplitHostPort(l.Address)
		domain := net.JoinHostPort(first.Domain, port)
		if first.Delivery == "gtm" {
			l.Address = domain
			return
		}
		options.Fallback = append(options.Fallback, l.Address)
		l.Address = domain
	}
	for i, e := range entries {
		if i != pick && first.Strategy != "fixed" {
			options.Fallback = append(options.Fallback, e.Address)
		}
	}
	if len(options.Fallback) > 0 {
		l.Entrances = options
	}
}
