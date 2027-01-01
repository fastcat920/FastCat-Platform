// Package packet adapts layer-3 system VPN packets to authenticated FCP flows.
// The application never exports a subscription URL or an unauthenticated VPN listener.
package packet

import (
	"context"
	"errors"
	"golang.org/x/net/dns/dnsmessage"
	"hash/maphash"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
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
	noAAAA     bool
	real       atomic.Pointer[realDNS]
	mu         sync.RWMutex
	ids        map[uint32]uint16
	collisions map[string]uint16
	names      []string
}

var dnsSeed = maphash.MakeSeed()

// The hash only indexes candidates. Always compare the full name so
// collisions cannot alias two destinations.
func (d *nameTable) lookup(key uint32, name string) uint16 {
	id := d.ids[key]
	if id == 0 || d.names[id-1] == name {
		return id
	}
	return d.collisions[name]
}
func (d *nameTable) address(name string, v6 bool) (netip.Addr, error) {
	key := uint32(maphash.String(dnsSeed, name))
	d.mu.RLock()
	idx := d.lookup(key, name)
	d.mu.RUnlock()
	if idx == 0 {
		// A concurrent A or AAAA request may have assigned it in the meantime.
		d.mu.Lock()
		idx = d.lookup(key, name)
		if idx == 0 && len(d.names) < 65534 {
			if d.ids == nil {
				d.ids = make(map[uint32]uint16)
			}
			d.names = append(d.names, name)
			idx = uint16(len(d.names))
			if d.ids[key] == 0 {
				d.ids[key] = idx
			} else {
				if d.collisions == nil {
					d.collisions = make(map[string]uint16)
				}
				d.collisions[name] = idx
			}
		}
		d.mu.Unlock()
		if idx == 0 {
			return netip.Addr{}, errDNS
		}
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
	return d.answerContext(context.Background(), b)
}
func (d *nameTable) answerContext(ctx context.Context, b []byte) ([]byte, error) {
	// Decode the one accepted question directly without allocating a slice.
	// Still fully validate all trailing records before assigning an address.
	var parser dnsmessage.Parser
	m, err := parser.Start(b)
	if err != nil || m.Response || m.OpCode != 0 {
		return nil, errDNS
	}
	q, err := parser.Question()
	if err != nil {
		return nil, errDNS
	}
	if _, err = parser.Question(); err != dnsmessage.ErrSectionDone {
		return nil, errDNS
	}
	if _, err = parser.AllAnswers(); err != nil {
		return nil, errDNS
	}
	if _, err = parser.AllAuthorities(); err != nil {
		return nil, errDNS
	}
	if _, err = parser.AllAdditionals(); err != nil {
		return nil, errDNS
	}
	h := strings.ToLower(strings.TrimSuffix(q.Name.String(), "."))
	if h == "" || len(h) > 253 || q.Class != dnsmessage.ClassINET || strings.ContainsAny(h, "[]/:\x00 ") {
		return nil, errDNS
	}
	out := dnsmessage.Message{Header: dnsmessage.Header{ID: m.ID, Response: true, RecursionDesired: m.RecursionDesired, RecursionAvailable: true}, Questions: []dnsmessage.Question{q}}
	// Header, encoded question name and type/class, then at most one
	// compressed AAAA answer (2-byte pointer, 10-byte fields, 16-byte IP).
	buf := make([]byte, 0, 12+int(q.Name.Length)+1+4+28)
	d.mu.RLock()
	noAAAA := d.noAAAA
	d.mu.RUnlock()
	if q.Type == dnsmessage.TypeA || q.Type == dnsmessage.TypeAAAA && !noAAAA {
		if real := d.real.Load(); real != nil {
			real.answer(ctx, &out, h)
			return out.AppendPack(buf)
		}
		ip, e := d.address(h, q.Type == dnsmessage.TypeAAAA)
		if e != nil {
			out.RCode = dnsmessage.RCodeServerFailure
			return out.AppendPack(buf)
		}
		r := dnsmessage.Resource{Header: dnsmessage.ResourceHeader{Name: q.Name, Class: q.Class, Type: q.Type, TTL: 15}}
		if ip.Is4() {
			r.Body = &dnsmessage.AResource{A: ip.As4()}
		} else {
			r.Body = &dnsmessage.AAAAResource{AAAA: ip.As16()}
		}
		out.Answers = []dnsmessage.Resource{r}
	}
	return out.AppendPack(buf)
}
