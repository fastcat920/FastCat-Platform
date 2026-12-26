package policy

import (
	"net/netip"
	"slices"
	"strings"
)

// Test the highest-priority rules directly to avoid a map lookup for early hits.
const directRuleCount = 2

// Every remaining routing rule belongs to one ordered chain, selected by a necessary
// condition. Positions refer to the live compiled rules (Geo data is bound
// later). One-based positions fit the 4096 rule limit; zero ends a chain.
type ruleIndex struct {
	exact, suffix    map[string]uint16
	subnet           map[netip.Prefix]uint16
	widths4, widths6 []int
	port             map[uint16]uint16
	other            uint16
	next             []uint16
}

func buildRuleIndex(rules []compiled) *ruleIndex {
	if len(rules) < 64 {
		return nil
	}
	x := &ruleIndex{exact: map[string]uint16{}, suffix: map[string]uint16{}, subnet: map[netip.Prefix]uint16{}, port: map[uint16]uint16{}, next: make([]uint16, len(rules))}
	indexed := 0
	for i := len(rules) - 1; i >= directRuleCount; i-- {
		pos := uint16(i + 1)
		r := &rules[i]
		switch {
		case r.dns != nil:
			// Resolver selection is a separate ordered pass.
			continue
		case r.mode == "full":
			x.next[i], x.exact[r.Domain] = x.exact[r.Domain], pos
		case r.mode == "" && r.Domain != "":
			x.next[i], x.suffix[r.Domain] = x.suffix[r.Domain], pos
		case r.prefix.IsValid():
			x.next[i], x.subnet[r.prefix] = x.subnet[r.prefix], pos
			widths := &x.widths6
			if r.prefix.Addr().Is4() {
				widths = &x.widths4
			}
			if bits := r.prefix.Bits(); !slices.Contains(*widths, bits) {
				*widths = append(*widths, bits)
			}
		case r.From != 0 && r.From == r.To:
			x.next[i], x.port[r.From] = x.port[r.From], pos
		default:
			x.next[i], x.other = x.other, pos
			continue
		}
		indexed++
	}
	if indexed < 32 {
		return nil
	}
	return x
}

// Check all predicates in each candidate chain. The earliest matching
// position wins across chains regardless of domain depth or prefix length.
func (x *ruleIndex) first(rules []compiled, network, host string, ip netip.Addr, port uint16) *compiled {
	best := uint16(len(rules) + 1)
	check := func(pos uint16) {
		for pos != 0 && pos < best {
			if rules[pos-1].accepts(network, host, ip, port) {
				best = pos
				return
			}
			pos = x.next[pos-1]
		}
	}
	if host != "" {
		check(x.exact[host])
		if len(x.suffix) > 0 {
			for tail := host; tail != ""; {
				check(x.suffix[tail])
				_, tail, _ = strings.Cut(tail, ".")
			}
		}
	}
	check(x.port[port])
	if ip.IsValid() {
		widths := x.widths6
		if ip.Is4() {
			widths = x.widths4
		}
		for _, bits := range widths {
			check(x.subnet[netip.PrefixFrom(ip, bits).Masked()])
		}
	}
	check(x.other)
	if int(best) > len(rules) {
		return nil
	}
	return &rules[best-1]
}
