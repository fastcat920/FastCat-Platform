// Package packet adapts layer-3 system VPN packets to authenticated FCP flows.
// The application never exports a subscription URL or an unauthenticated VPN listener.
package packet

import (
	"errors"
	"golang.org/x/net/dns/dnsmessage"
	"net/netip"
	"strings"
	"sync"
)

var (
	resolver = netip.MustParseAddr("100.69.0.2")
	pool4    = netip.MustParsePrefix("198.18.0.0/15")
	pool6    = netip.MustParsePrefix("fd52:fc:1::/96")
	errDNS   = errors.New("invalid VPN DNS request")
)

// Addresses never change owners during a session, even if a client caches
// beyond the TTL. Unassigned addresses in either pool are always rejected.
type nameTable struct {
	mu    sync.RWMutex
	ids   map[string]int
	names []string
}

func (d *nameTable) address(name string, v6 bool) (netip.Addr, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.ids == nil {
		d.ids = map[string]int{}
	}
	idx := d.ids[name]
	if idx == 0 {
		if len(d.names) >= 65534 {
			return netip.Addr{}, errDNS
		}
		d.names = append(d.names, name)
		idx = len(d.names)
		d.ids[name] = idx
	}
	if v6 {
		a := pool6.Addr().As16()
		a[14] = byte(idx >> 8)
		a[15] = byte(idx)
		return netip.AddrFrom16(a), nil
	}
	return netip.AddrFrom4([4]byte{198, 18, byte(idx >> 8), byte(idx)}), nil
}

func (d *nameTable) host(ip netip.Addr) (string, bool) {
	if !pool4.Contains(ip) && !pool6.Contains(ip) {
		return ip.String(), true
	}
	b := ip.As16()
	if ip.Is4() && b[13] != 18 || ip.Is6() && (b[12] != 0 || b[13] != 0) {
		return "", false
	}
	n := int(b[14])<<8 | int(b[15])
	d.mu.RLock()
	defer d.mu.RUnlock()
	if n == 0 || n > len(d.names) {
		return "", false
	}
	return d.names[n-1], true
}

func (d *nameTable) answer(b []byte) ([]byte, error) {
	var m dnsmessage.Message
	if m.Unpack(b) != nil || m.Response || m.OpCode != 0 || len(m.Questions) != 1 {
		return nil, errDNS
	}
	q := m.Questions[0]
	h := strings.ToLower(strings.TrimSuffix(q.Name.String(), "."))
	if h == "" || len(h) > 253 || q.Class != dnsmessage.ClassINET || strings.ContainsAny(h, "[]/:\x00 ") {
		return nil, errDNS
	}
	out := dnsmessage.Message{Header: dnsmessage.Header{ID: m.ID, Response: true, RecursionDesired: m.RecursionDesired, RecursionAvailable: true}, Questions: m.Questions}
	if q.Type == dnsmessage.TypeA || q.Type == dnsmessage.TypeAAAA {
		ip, e := d.address(h, q.Type == dnsmessage.TypeAAAA)
		if e != nil {
			out.RCode = dnsmessage.RCodeServerFailure
			return out.Pack()
		}
		r := dnsmessage.Resource{Header: dnsmessage.ResourceHeader{Name: q.Name, Class: q.Class, Type: q.Type, TTL: 15}}
		if ip.Is4() {
			r.Body = &dnsmessage.AResource{A: ip.As4()}
		} else {
			r.Body = &dnsmessage.AAAAResource{AAAA: ip.As16()}
		}
		out.Answers = []dnsmessage.Resource{r}
	}
	return out.Pack()
}
