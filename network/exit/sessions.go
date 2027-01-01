package exit

import (
	"fastcat.local/platform/api"
	"slices"
	"strings"
	"time"
)

// Sessions counts only authenticated device connections. Self-tests and
// synthetic route permits never enter n.open. No IP or user ID is exported.
func (n *Node) Sessions() []api.EntrySessions {
	values, _ := n.Snapshot(false)
	return values
}

// Snapshot shares the existing connection walk. Grant references never leave
// the authenticated control channel and are deduplicated after the lock.
func (n *Node) Snapshot(includeGrants bool) ([]api.EntrySessions, []string) {
	grants := []string{}
	type sample struct {
		count, measured int64
		elapsed         time.Duration
	}
	type key struct{ line, entry string }
	groups := make(map[key]*sample)
	n.mu.Lock()
	for c, g := range n.open {
		if c.Context().Err() != nil {
			continue
		}
		if includeGrants && g.ID != "" {
			grants = append(grants, g.ID)
		}
		k := key{g.Line, g.Entrance}
		s := groups[k]
		if s == nil {
			s = &sample{}
			groups[k] = s
		}
		s.count++
		if d := c.ConnectionStats().SmoothedRTT; d > 0 {
			s.measured++
			s.elapsed += d
		}
	}
	n.mu.Unlock()
	out := make([]api.EntrySessions, 0, len(groups))
	for id, g := range groups {
		v := api.EntrySessions{ID: id.entry, Line: id.line, Active: g.count}
		if g.measured > 0 {
			v.RTT = max(1, (g.elapsed / time.Duration(g.measured)).Round(time.Millisecond).Milliseconds())
		}
		out = append(out, v)
	}
	slices.SortFunc(out, func(a, b api.EntrySessions) int {
		if a.Line != b.Line {
			return strings.Compare(a.Line, b.Line)
		}
		return strings.Compare(a.ID, b.ID)
	})
	slices.Sort(grants)
	return out, slices.Compact(grants)
}
