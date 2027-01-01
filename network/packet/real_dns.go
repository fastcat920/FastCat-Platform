package packet

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sync"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

// Lookup resolves exactly one DNS family through the connection's resolver.
// A nil lookup retains the synthetic address table used by existing profiles.
type Lookup func(context.Context, string, bool) ([]netip.Addr, error)

const realTTL = 15 * time.Second
const maxRealNames = 4096

type realHint struct {
	name  string
	until time.Time
}
type realDNS struct {
	lookup Lookup
	mu     sync.Mutex
	hints  map[netip.Addr]realHint
}
type domainKey struct{}

// ResolvedDomain is only a policy hint. Never re-resolve this name or change
// the IP the application actually connected to. An empty, present hint means
// two active names shared the address and direct routing is not safe.
func ResolvedDomain(ctx context.Context) (string, bool) {
	h, ok := ctx.Value(domainKey{}).(string)
	return h, ok
}

func (p *Stack) SetResolver(lookup Lookup) {
	var real *realDNS
	if lookup != nil {
		real = &realDNS{lookup: lookup, hints: make(map[netip.Addr]realHint)}
	}
	p.dns.real.Store(real)
}

func (r *realDNS) annotate(ctx context.Context, ip netip.Addr) context.Context {
	if r == nil {
		return ctx
	}
	r.mu.Lock()
	hint, ok := r.hints[ip]
	if ok && !time.Now().Before(hint.until) {
		delete(r.hints, ip)
		ok = false
	}
	r.mu.Unlock()
	if !ok {
		return ctx
	}
	return context.WithValue(ctx, domainKey{}, hint.name)
}

func (r *realDNS) record(ip netip.Addr, host string, now time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	old, seen := r.hints[ip]
	if !seen && len(r.hints) >= maxRealNames {
		for addr, hint := range r.hints {
			if !now.Before(hint.until) {
				delete(r.hints, addr)
			}
		}
		if len(r.hints) >= maxRealNames {
			return false
		}
	}
	if seen && now.Before(old.until) && old.name != host {
		host = ""
	}
	r.hints[ip] = realHint{name: host, until: now.Add(realTTL)}
	return true
}

func (r *realDNS) answer(ctx context.Context, out *dnsmessage.Message, host string) {
	q := out.Questions[0]
	v6 := q.Type == dnsmessage.TypeAAAA
	query, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	addresses, err := r.lookup(query, host, v6)
	if err != nil {
		var missing *net.DNSError
		if errors.As(err, &missing) && missing.IsNotFound {
			return
		} // IPv4-only host, no AAAA
		out.RCode = dnsmessage.RCodeServerFailure
		return
	}
	now := time.Now()
	for _, ip := range addresses {
		if ip.Is6() != v6 || ip.Zone() != "" || ip.Is4In6() || !ip.IsGlobalUnicast() || ip.IsPrivate() || pool4.Contains(ip) || ip == resolver {
			continue
		}
		if !r.record(ip, host, now) {
			continue
		}
		answer := dnsmessage.Resource{Header: dnsmessage.ResourceHeader{Name: q.Name, Class: q.Class, Type: q.Type, TTL: uint32(realTTL / time.Second)}}
		if v6 {
			answer.Body = &dnsmessage.AAAAResource{AAAA: ip.As16()}
		} else {
			answer.Body = &dnsmessage.AResource{A: ip.As4()}
		}
		out.Answers = append(out.Answers, answer)
		if len(out.Answers) == 4 {
			break
		}
	}
	if len(out.Answers) == 0 && len(addresses) > 0 {
		out.RCode = dnsmessage.RCodeServerFailure
	}
}
