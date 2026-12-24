package control

import (
	"context"
	"errors"
	"log"
	"net/netip"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"fastcat.local/platform/internal/gtm"
)

type gtmRecords struct {
	at    time.Time
	names map[string][]routeEntry
}
type gtmSnapshot struct{ current atomic.Pointer[gtmRecords] }

func (v *gtmSnapshot) answer(name string, v6 bool, salt uint16) (netip.Addr, bool, bool) {
	data := v.current.Load()
	if data == nil || time.Since(data.at) > 30*time.Second {
		return netip.Addr{}, false, false
	}
	entries, exists := data.names[name]
	var eligible []routeEntry
	for _, entry := range entries {
		if ip, err := netip.ParseAddr(entry.Address); err == nil && ip.Is6() == v6 {
			if entry.Strategy == "auto" {
				entry.Strategy = "weighted"
			}
			eligible = append(eligible, entry)
		}
	}
	if len(eligible) == 0 {
		return netip.Addr{}, exists, true
	}
	i := entranceIndex(eligible, name+"\x00"+strconv.Itoa(int(salt)))
	return netip.MustParseAddr(eligible[i].Address), true, true
}

// Only active healthy branches are published. No DNS packet triggers a DB
// query. Expired snapshots fail closed while the control store is unavailable.
func (v *gtmSnapshot) refresh(ctx context.Context, s *Server, zone string) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	rows, err := s.DB.Query(ctx, `SELECT e.line_id,e.domain,e.address,e.weight,e.strategy,e.active
    FROM route_entries e JOIN available_lines l ON l.id=e.line_id
    WHERE e.managed_dns ORDER BY e.line_id,e.branch`)
	if err != nil {
		return err
	}
	defer rows.Close()
	data := &gtmRecords{at: time.Now(), names: map[string][]routeEntry{}}
	for rows.Next() {
		var line string
		var item routeEntry
		if err := rows.Scan(&line, &item.Domain, &item.Address, &item.Weight, &item.Strategy, &item.Active); err != nil {
			return err
		}
		// Publish only the endpoint verified by the active deployment.
		// Editing inventory must not move live DNS ahead of the listeners.
		addr, parseErr := netip.ParseAddrPort(item.Address)
		if parseErr != nil || addr.Port() == 0 || item.Domain != line+"."+zone || !publicRouteIP(addr.Addr().Unmap()) {
			continue
		}
		item.Address = addr.Addr().Unmap().String()
		data.names[item.Domain] = append(data.names[item.Domain], item)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	v.current.Store(data)
	return nil
}

// StartGTM is opt-in. No DNS listeners are opened by a default deployment.
func (s *Server) StartGTM(ctx context.Context, addr, zone, servers string) error {
	if addr == "" && zone == "" && servers == "" {
		return nil
	}
	zone = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(zone)), ".")
	ns := strings.Split(servers, ",")
	for i, n := range ns {
		ns[i] = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(n)), ".")
		if !validHostName(ns[i]) {
			return errors.New("invalid FCP_GTM_NS")
		}
	}
	if !validHostName(zone) {
		return errors.New("invalid FCP_GTM_ZONE")
	}
	snapshot := &gtmSnapshot{}
	if err := snapshot.refresh(ctx, s, zone); err != nil {
		return err
	}
	dns, err := gtm.Listen(addr, zone, ns, snapshot.answer)
	if err != nil {
		return err
	}
	s.GTMZone = zone
	go func() {
		if err := dns.Serve(ctx); err != nil {
			log.Printf("GTM listener stopped: %v", err)
		}
	}()
	go func() {
		tick := time.NewTicker(5 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				if err := snapshot.refresh(ctx, s, zone); err != nil && ctx.Err() == nil {
					log.Printf("GTM refresh failed (%T)", err)
				}
			}
		}
	}()
	return nil
}
