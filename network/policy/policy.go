// Package policy validates and applies operator-managed outbound rules.
// First matching rule wins. Lookup results are pinned for the actual dial.
package policy

import (
	"context"
	"errors"
	"fastcat.local/platform/network/transit"
	"fmt"
	"golang.org/x/net/idna"
	"golang.org/x/sync/singleflight"
	"net"
	"net/netip"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

var (
	ErrDenied = errors.New("outbound denied")
	ErrDNS    = errors.New("resolver unavailable")
	ErrPolicy = errors.New("invalid outbound policy")
	ErrOutlet = errors.New("selected outlet unavailable")
)

type Config struct {
	Default string `json:"default"`
	DNS     string `json:"dns,omitempty"`
	Rules   []Rule `json:"rules"`
}
type Rule struct {
	Priority int    `json:"priority"`
	Domain   string `json:"domain,omitempty"`
	Prefix   string `json:"prefix,omitempty"`
	Network  string `json:"network,omitempty"`
	From     uint16 `json:"from,omitempty"`
	To       uint16 `json:"to,omitempty"`
	Action   string `json:"action"`
}
type compiled struct {
	geoKey string
	geo    *geoSet
	Rule
	prefix  netip.Prefix
	mode    string
	pattern *regexp.Regexp
	dns     Resolver
}
type Resolver interface {
	LookupNetIP(context.Context, string, string) ([]netip.Addr, error)
}
type Engine struct {
	lookups  singleflight.Group
	dnsRules []int
	active   atomic.Pointer[Engine]
	pending  bool
	rules    []compiled
	index    *ruleIndex
	fallback string
	resolver Resolver
	outlets  map[string]transit.DialTarget
	private  []netip.Prefix
}
type Decision struct {
	Action, Address string
	Priority        int
}

func domain(h string) (string, error) {
	value, err := idna.Lookup.ToASCII(strings.TrimSuffix(h, "."))
	if err != nil || value == "" || len(value) > 253 || strings.ContainsAny(value, "/:%@ []") {
		return "", ErrPolicy
	}
	for _, label := range strings.Split(value, ".") {
		if len(label) == 0 || len(label) > 63 {
			return "", ErrPolicy
		}
	}
	return strings.ToLower(value), nil
}
func New(c Config, outlets map[string]transit.DialTarget, local []netip.Prefix) (*Engine, error) {
	e := &Engine{fallback: c.Default, resolver: net.DefaultResolver, outlets: map[string]transit.DialTarget{}, private: append([]netip.Prefix(nil), local...)}
	for _, p := range local {
		if !p.IsValid() || p.Bits() != p.Addr().BitLen() {
			return nil, ErrPolicy
		}
	}
	for id, d := range outlets {
		if id == "" || d == nil {
			return nil, ErrPolicy
		}
		e.outlets["exit:"+id] = d
	}
	valid := func(s string) bool {
		if strings.HasPrefix(s, "proxy:") || strings.HasPrefix(s, "bundle:") {
			e.pending = true
			return len(s) > 6
		}
		return s == "deny" || s == "direct" || e.outlets[s] != nil
	}
	if !valid(c.Default) || len(c.Rules) > 4096 {
		return nil, ErrPolicy
	}
	if c.DNS != "" {
		addr, err := netip.ParseAddrPort(c.DNS)
		if err != nil || addr.Port() == 0 || addr.Addr().Zone() != "" || !e.allowed(addr.Addr()) {
			return nil, ErrPolicy
		}
		e.resolver = &net.Resolver{PreferGo: true, StrictErrors: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, network, c.DNS)
		}}
	}
	seen := map[int]bool{}
	for _, r := range c.Rules {
		item := compiled{}
		if server, ok := strings.CutPrefix(r.Action, "dns:"); ok {
			if r.Domain == "" || r.Prefix != "" || r.Network != "" || r.From != 0 {
				return nil, ErrPolicy
			}
			d, err := New(Config{Default: "direct", DNS: server}, nil, local)
			if err != nil || server == "" {
				return nil, ErrPolicy
			}
			item.dns = d.resolver
			r.Action = "direct"
		}
		if r.Priority < 1 || seen[r.Priority] || !valid(r.Action) || r.Network != "" && r.Network != "tcp" && r.Network != "udp" || r.From == 0 && r.To > 0 || r.To != 0 && r.To < r.From {
			return nil, ErrPolicy
		}
		if r.From != 0 && r.To == 0 {
			r.To = r.From
		}
		seen[r.Priority] = true
		var err error
		if r.Domain != "" {
			if mode, value, ok := strings.Cut(r.Domain, ":"); ok {
				if value == "" {
					return nil, ErrPolicy
				}
				item.mode = mode
				switch mode {
				case "geosite":
					if !geoName.MatchString(r.Domain) {
						return nil, ErrPolicy
					}
					item.geoKey = r.Domain
					e.pending = true
				case "regexp":
					item.pattern, err = regexp.Compile(value)
				case "keyword":
					r.Domain = strings.ToLower(value)
				case "full":
					r.Domain, err = domain(value)
				default:
					return nil, ErrPolicy
				}
			} else {
				r.Domain, err = domain(r.Domain)
			}
			if err != nil {
				return nil, ErrPolicy
			}
		}
		item.Rule = r
		if strings.HasPrefix(r.Prefix, "geoip:") {
			if !geoName.MatchString(r.Prefix) || item.geoKey != "" {
				return nil, ErrPolicy
			}
			item.geoKey = r.Prefix
			e.pending = true
		} else if r.Prefix != "" {
			item.prefix, err = netip.ParsePrefix(r.Prefix)
			if err != nil || item.prefix != item.prefix.Masked() || item.prefix.Addr().Is4In6() {
				return nil, ErrPolicy
			}
		}
		e.rules = append(e.rules, item)
	}
	sort.Slice(e.rules, func(i, j int) bool { return e.rules[i].Priority < e.rules[j].Priority })
	for i, r := range e.rules {
		if r.dns != nil {
			e.dnsRules = append(e.dnsRules, i)
		}
	}
	e.index = buildRuleIndex(e.rules)
	return e, nil
}

var special = []netip.Prefix{
	netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("240.0.0.0/4"), netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("2001::/32"), netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("::/96"),
}

func (e *Engine) allowed(a netip.Addr) bool {
	if !a.IsValid() || a.Zone() != "" {
		return false
	}
	a = a.Unmap()
	if a.IsLinkLocalUnicast() || a.IsUnspecified() || a.IsMulticast() {
		return false
	}
	for _, p := range e.private {
		if p.Contains(a) {
			return true
		}
	}
	if !a.IsGlobalUnicast() || a.IsPrivate() || a.IsLoopback() {
		return false
	}
	for _, p := range special {
		if p.Contains(a) {
			return false
		}
	}
	return true
}
func (r compiled) matches(host string) bool {
	if r.Domain == "" {
		return true
	}
	if host == "" {
		return false
	}
	switch r.mode {
	case "geosite":
		return r.geo != nil && r.geo.domain(host)
	case "regexp":
		return r.pattern.MatchString(host)
	case "keyword":
		return strings.Contains(host, r.Domain)
	case "full":
		return host == r.Domain
	}
	return host == r.Domain || strings.HasSuffix(host, "."+r.Domain)
}
func (r *compiled) accepts(network, host string, ip netip.Addr, port uint16) bool {
	if r.Network != "" && r.Network != network || r.From != 0 && (port < r.From || port > r.To) {
		return false
	}
	if r.dns != nil || !r.matches(host) {
		return false
	}
	if r.geo != nil && r.Prefix != "" && !r.geo.ip(ip) {
		return false
	}
	return !r.prefix.IsValid() || r.prefix.Contains(ip)
}
func (e *Engine) decision(network, host string, ip netip.Addr, port uint16) Decision {
	d := Decision{Action: e.fallback, Address: netip.AddrPortFrom(ip, port).String()}
	direct := len(e.rules)
	if e.index != nil {
		direct = directRuleCount
	}
	for i := range direct {
		r := &e.rules[i]
		if r.accepts(network, host, ip, port) {
			d.Action, d.Priority = r.Action, r.Priority
			return d
		}
	}
	if e.index != nil {
		if r := e.index.first(e.rules, network, host, ip, port); r != nil {
			d.Action, d.Priority = r.Action, r.Priority
		}
	}
	return d
}
func (e *Engine) Resolve(ctx context.Context, network, target string) ([]Decision, error) {
	if x := e.active.Load(); x != nil {
		return x.Resolve(ctx, network, target)
	}
	if e.pending {
		return nil, ErrOutlet
	}
	h, p, err := net.SplitHostPort(target)
	v, pe := strconv.ParseUint(p, 10, 16)
	if err != nil || h == "" || pe != nil || v == 0 || network != "tcp" && network != "udp" {
		return nil, ErrPolicy
	}
	var ips []netip.Addr
	if addr, err := netip.ParseAddr(h); err == nil {
		ips = []netip.Addr{addr}
		h = ""
	} else {
		normalized, err := domain(h)
		if err != nil {
			return nil, err
		}
		h = normalized
		timeout, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
		resolver := e.resolver
		for _, i := range e.dnsRules {
			r := &e.rules[i]
			if r.matches(h) {
				resolver = r.dns
				break
			}
		}
		if ctx.Err() != nil {
			return nil, ErrDNS
		}
		// A policy snapshot selects the same resolver for a given hostname.
		// Only overlap concurrent lookups. Never cache past the response.
		result := e.lookups.DoChan(h, func() (any, error) {
			shared, stop := context.WithTimeout(context.WithoutCancel(ctx), 4*time.Second)
			defer stop()
			return resolver.LookupNetIP(shared, "ip", h+".")
		})
		select {
		case <-timeout.Done():
			return nil, ErrDNS
		case response := <-result:
			ips, _ = response.Val.([]netip.Addr)
			err = response.Err
		}
		if err != nil || len(ips) == 0 {
			return nil, ErrDNS
		}
	}
	var out []Decision
	for _, ip := range ips {
		ip = ip.Unmap()
		if !e.allowed(ip) {
			continue
		}
		d := e.decision(network, h, ip, uint16(v))
		if d.Action != "deny" {
			out = append(out, d)
		}
	}
	if len(out) == 0 {
		return nil, ErrDenied
	}
	return out, nil
}

type traceKey struct{}

// TraceEgress observes the real dial decision for a single request. Never run
// a second DNS lookup for diagnostics or export the resolved address. The
// transport may finish a dial concurrently with a request timeout.
func TraceEgress(ctx context.Context) (context.Context, func() string) {
	var route atomic.Value
	return context.WithValue(ctx, traceKey{}, &route), func() string {
		action, _ := route.Load().(string)
		return action
	}
}

func (e *Engine) Dial(ctx context.Context, line, network, target string) (net.Conn, error) {
	if x := e.active.Load(); x != nil {
		return x.Dial(ctx, line, network, target)
	}
	if e.pending {
		return nil, ErrOutlet
	}
	list, err := e.Resolve(ctx, network, target)
	if err != nil {
		return nil, err
	}
	// Retries below are confined to this action.
	if trace, ok := ctx.Value(traceKey{}).(*atomic.Value); ok {
		trace.Store(list[0].Action)
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	for _, d := range list {
		if d.Action != list[0].Action {
			continue
		}
		var c net.Conn
		if d.Action == "direct" {
			c, err = (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, network, d.Address)
		} else {
			c, err = e.outlets[d.Action](ctx, network, d.Address)
			if err != nil {
				err = fmt.Errorf("%w: %w", ErrOutlet, err)
			}
		}
		if err == nil {
			return c, nil
		}
		if ctx.Err() != nil {
			break
		}
	}
	return nil, err
}
