package client

import (
	"context"
	"slices"
	"time"

	"fastcat.local/platform/internal/membudget"
	"fastcat.local/platform/network/protocol"
)

// Saturation is bounded independently of the connect timeout. Two slots on
// the primary are reserved for health checks even with all data slots busy.
func (c *Connection) acquire(ctx context.Context, failed *link, probe bool) (*link, error) {
	var limit time.Time
	for {
		primary, err := c.refresh(ctx, failed)
		if err != nil {
			return nil, err
		}
		failed = nil
		c.mu.Lock()
		if err = c.valid(); err != nil {
			c.mu.Unlock()
			return nil, err
		}
		if len(c.links) == 0 || c.links[0] != primary || !primary.live() || primary.renew.IsZero() {
			c.mu.Unlock()
			continue
		}
		for i := len(c.links) - 1; i > 0; i-- {
			l := c.links[i]
			if !l.live() || !time.Now().Before(l.renew) {
				c.links = slices.Delete(c.links, i, i+1)
				c.retire(l)
			}
		}
		var available *link
		if probe {
			if c.stats.Probes < reserved && primary.used < protocol.StreamLimit {
				available = primary
			}
		} else if c.stats.Active-c.stats.Probes < dataLimit {
			for i, l := range c.links {
				capacity := protocol.StreamLimit
				if i == 0 {
					capacity -= reserved - l.probes
				}
				if l.used < capacity {
					available = l
					break
				}
			}
		}
		if available != nil {
			available.stop()
			available.used++
			c.stats.Active++
			c.stats.Acquired++
			if probe {
				c.stats.Probes++
				available.probes++
			}
			c.stats.Peak = max(c.stats.Peak, c.stats.Active)
			c.mu.Unlock()
			return available, nil
		}
		canGrow := !probe && len(c.links) < maxLinks && c.stats.Active-c.stats.Probes < dataLimit && time.Now().After(c.retryGrowth)
		if canGrow && !c.growing {
			cl, roots, gen := c.API, c.trust, c.generation
			dial, cancel := context.WithTimeout(ctx, c.timeout())
			c.growing = true
			c.cancelGrowth = cancel
			c.workers.Add(1)
			c.mu.Unlock()
			extra, _ := cl.probe(dial, primary.Line, roots, "")
			c.workers.Done()
			cancel()
			c.mu.Lock()
			c.growing = false
			c.cancelGrowth = nil
			stale := len(c.links) == 0 || c.links[0] != primary || c.generation != gen || c.valid() != nil
			if !stale && extra != nil && ctx.Err() == nil {
				extra.renew = extra.Expires.Add(-time.Until(extra.Expires) / 4)
				l := &link{Selection: extra}
				c.links = append(c.links, l)
				c.stats.Expansions++
				c.idle(l)
			} else {
				extra.Close()
				if !stale && ctx.Err() == nil {
					c.retryGrowth = time.Now().Add(capacityWait)
				}
			}
			c.wake()
			c.mu.Unlock()
			if !stale && extra == nil && ctx.Err() == nil {
				return nil, ErrUnavailable
			}
			continue
		}
		changed := c.watch()
		waitingForGrowth := c.growing && canGrow
		if !waitingForGrowth && limit.IsZero() {
			c.stats.Waits++
			limit = time.Now().Add(capacityWait)
		}
		if !limit.IsZero() && time.Until(limit) <= 0 {
			c.stats.Timeouts++
			c.mu.Unlock()
			return nil, ErrCapacity
		}
		c.mu.Unlock()
		var ticks <-chan time.Time
		var t *time.Timer
		if !limit.IsZero() {
			t = time.NewTimer(time.Until(limit))
			ticks = t.C
		}
		select {
		case <-ctx.Done():
			if t != nil {
				t.Stop()
			}
			return nil, ctx.Err()
		case <-changed:
			if t != nil {
				t.Stop()
			}
		case <-ticks:
			c.mu.Lock()
			c.stats.Timeouts++
			c.mu.Unlock()
			return nil, ErrCapacity
		}
	}
}
func (c *Connection) idle(l *link) {
	wait := c.IdleTimeout
	adaptive := wait <= 0
	if adaptive {
		wait = 10 * time.Second
	}
	last := time.Now()
	l.last = last
	l.idle = time.AfterFunc(wait, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if l.idle == nil || l.used != 0 || l.last != last {
			return
		}
		// Recheck pressure after the quiet period. A connection can become
		// idle well before a burst on the other links.
		if adaptive && time.Since(last) < 30*time.Second && !membudget.Pressure(0) {
			l.idle.Reset(min(10*time.Second, 30*time.Second-time.Since(last)))
			return
		}
		if i := slices.Index(c.links, l); i > 0 {
			c.links = slices.Delete(c.links, i, i+1)
			l.idle = nil
			l.Close()
			c.stats.Shrinks++
			c.wake()
		}
	})
}

func (c *Connection) release(l *link, probe bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	l.used--
	c.stats.Released++
	c.stats.Active--
	if probe {
		c.stats.Probes--
		l.probes--
	}
	if l.used == 0 {
		if i := slices.Index(c.draining, l); i >= 0 {
			c.draining = slices.Delete(c.draining, i, i+1)
			l.Close()
		} else if slices.Index(c.links, l) > 0 {
			c.idle(l)
		}
	}
	c.wake()
}
