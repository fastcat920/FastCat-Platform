package exit

import (
	"context"
	"sync"
	"time"
)

// Share pacing by account across concurrent streams and device connections.
// Accounting uses delivered bytes, never the reservation size.
type pacing struct {
	mu   sync.Mutex
	next time.Time
	refs int
}

func (n *Node) pace(id string) (func(context.Context, int) bool, func()) {
	bps := n.BytesPerSecond
	if bps <= 0 {
		return func(context.Context, int) bool { return true }, func() {}
	}
	n.mu.Lock()
	if n.rates == nil {
		n.rates = map[string]*pacing{}
	}
	r := n.rates[id]
	if r == nil {
		r = &pacing{}
		n.rates[id] = r
	}
	r.refs++
	n.mu.Unlock()
	return func(ctx context.Context, size int) bool {
			if ctx.Err() != nil {
				return false
			}
			r.mu.Lock()
			now := time.Now()
			if r.next.Before(now) {
				r.next = now
			}
			r.next = r.next.Add(time.Duration(int64(size) * int64(time.Second) / int64(bps)))
			wait := time.Until(r.next)
			r.mu.Unlock()
			if wait <= 0 {
				return true
			}
			t := time.NewTimer(wait)
			defer t.Stop()
			select {
			case <-ctx.Done():
				return false
			case <-t.C:
				return true
			}
		}, func() {
			n.mu.Lock()
			defer n.mu.Unlock()
			r.refs--
			if r.refs == 0 {
				delete(n.rates, id)
			}
		}
}
func (n *Node) Available() bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.failed == nil && !n.updated.IsZero() && time.Since(n.updated) < n.MaxStale
}
