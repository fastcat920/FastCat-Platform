package client

import (
	"context"
	"errors"
	"slices"
	"time"

	"fastcat.local/platform/api"
)

// Retain enough of a grant lookup to refresh the native display without
// fetching the same list twice. Never expose addresses or trust material.
type networkSnapshot struct {
	base, trust string
	at          time.Time
	view        api.Network
}

func displaySnapshot(n api.Network, base string) networkSnapshot {
	view := api.Network{Unavailable: n.Unavailable, Version: n.Version, Groups: n.Groups, Lines: make([]api.Line, len(n.Lines))}
	for i, l := range n.Lines {
		view.Lines[i] = api.Line{ID: l.ID, Name: l.Name}
	}
	return networkSnapshot{base: base, trust: api.Hash(n.Trust), at: time.Now(), view: view}
}

func (c *Connection) Version() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.snapshot.view.Version
}

// DisplaySince returns an immutable redacted list for this control endpoint.
func (c *Connection) DisplaySince(base string, after time.Time) (api.Network, time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.snapshot
	if s.base != base || !s.at.After(after) {
		return api.Network{}, time.Time{}
	}
	return s.view, s.at
}

func eligible(lines []api.Line, current api.Line) bool {
	for _, l := range lines {
		if l.ID == current.ID && l.ServerName == current.ServerName {
			return l.Address == current.Address || l.Entrances != nil && slices.Contains(l.Entrances.Fallback, current.Address)
		}
	}
	return false
}

// ObserveNetwork reacts only to changes that affect the selected transport.
// Renames, unrelated lines and a healthy entrance moving down the list must
// not interrupt streams. A removed endpoint cannot be used for new opens.
func (c *Connection) ObserveNetwork(n api.Network) {
	if n.Version == "" || n.Lines == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.observeNetworkLocked(n)
}
func (c *Connection) observeNetworkLocked(n api.Network) {
	if c.closed {
		return
	}
	if c.snapshot.view.Version == n.Version && c.snapshot.base == c.API.Base {
		c.snapshot.at = time.Now()
		return
	}
	next := displaySnapshot(n, c.API.Base)
	keep := len(c.links) > 0 && c.snapshot.trust == next.trust && eligible(Members(n, c.Group), c.links[0].Line)
	c.snapshot = next
	if keep && !c.refreshing {
		return
	}
	c.generation++
	if c.cancelRefresh != nil {
		c.cancelRefresh()
	}
	if !keep {
		// An explicit loss of entitlement is authoritative even if a later
		// network or grant request would fail. Do not drain these streams.
		denied := api.Error{Code: n.Unavailable}
		if len(n.Lines) == 0 && permanent(denied) {
			c.rejectLocked(denied)
			return
		}
		if c.Group != "" && len(c.links) > 0 && !slices.ContainsFunc(Members(n, c.Group), func(l api.Line) bool { return l.ID == c.links[0].Line.ID }) {
			// A service removed from the chosen group must not continue receiving
			// traffic on a previous open stream.
			c.dropLinks()
		} else if len(c.links) > 0 {
			c.links[0].renew = time.Time{}
		}
		if c.cancelGrowth != nil {
			c.cancelGrowth()
		}
	}
	c.repair.retry = time.Time{}
	c.repair.signal()
	c.wake()
}

// Within the chosen line try an alternate physical entrance first. Keep the
// failed address last in case it was a transient failure. Never escape a
// manual selection or a selected group.
func candidates(n api.Network, line, group string, failed api.Line) []api.Line {
	lines := slices.Clone(Members(n, group))
	if line != "" {
		lines = slices.DeleteFunc(lines, func(l api.Line) bool { return l.ID != line })
	}
	if failed.ID == "" {
		return lines
	}
	for i, l := range lines {
		if l.ID != failed.ID {
			continue
		}
		if l.Entrances == nil || len(l.Entrances.Fallback) == 0 {
			if len(lines) > 1 && l.Address == failed.Address {
				lines = slices.Delete(lines, i, i+1)
			}
			break
		}
		all := append([]string{l.Address}, l.Entrances.Fallback...)
		if pos := slices.Index(all, failed.Address); pos >= 0 {
			all = append(slices.Delete(all, pos, pos+1), failed.Address)
			lines[i].Address = all[0]
			lines[i].Entrances = &api.Entrances{Fallback: all[1:]}
		}
		break
	}
	return lines
}

const recoveryWindow = time.Minute

type recovery struct {
	changed      chan struct{}
	cancel       context.CancelFunc
	failed       api.Line
	retry, until time.Time
	delay        time.Duration
	fatal        error
}

// Data-stream releases wake pool waiters, but should not rebuild the
// grant renewal timer on every HTTP request.
func (r *recovery) signal() {
	select {
	case r.changed <- struct{}{}:
	default:
	}
}
func (r *recovery) clear() { *r = recovery{cancel: r.cancel, changed: r.changed} }
func (r *recovery) backoff() {
	if r.cancel == nil {
		return
	}
	now := time.Now()
	if r.until.IsZero() {
		r.until = now.Add(recoveryWindow)
	}
	r.delay = min(8*time.Second, max(time.Second, r.delay*2))
	r.retry = now.Add(r.delay)
}
func permanent(err error) bool {
	var e api.Error
	if errors.As(err, &e) {
		switch e.Code {
		case "unauthorized", "no_access", "config_expired", "invalid_trust", "group_unreachable", "group_empty", "no_plan", "expired", "quota_exhausted", "no_authorized_line":
			return true
		}
	}
	return false
}

// Permission or trust failures apply to both the current pool and older
// connections that still have a stream open during a grant renewal.
func (c *Connection) rejectLocked(err error) {
	if c.repair.cancel != nil {
		c.repair.fatal = err
	}
	if c.cancelGrowth != nil {
		c.cancelGrowth()
	}
	c.dropLinks()
	c.repair.signal()
	c.wake()
}

// StartRecovery is for established VPN/proxy sessions only. Probes and
// previews do not spawn reconnect loops. Close cancels both I/O and timers.
func (c *Connection) StartRecovery() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || len(c.links) == 0 || c.repair.cancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	c.repair.cancel = cancel
	c.repair.changed = make(chan struct{}, 1)
	c.workers.Go(func() { c.maintain(ctx) })
	c.workers.Go(func() { c.watchNetwork(ctx) })
}
func (c *Connection) Recovering() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.repair.cancel != nil && c.valid() == nil && (len(c.links) == 0 || !c.links[0].live() || c.links[0].renew.IsZero())
}

func (c *Connection) maintain(ctx context.Context) {
	for ctx.Err() == nil {
		c.mu.Lock()
		if c.valid() != nil {
			c.mu.Unlock()
			return
		}
		var lost <-chan struct{}
		due := c.repair.retry
		if len(c.links) > 0 && c.links[0].live() {
			primary := c.links[0]
			lost = primary.Conn.Context().Done()
			due = primary.renew
		}
		for _, deadline := range []time.Time{c.repair.until, c.validUntil} {
			if !deadline.IsZero() && deadline.Before(due) {
				due = deadline
			}
		}
		changed := c.repair.changed
		c.mu.Unlock()
		if wait := time.Until(due); wait > 0 {
			timer := time.NewTimer(wait)
			select {
			case <-ctx.Done():
			case <-timer.C:
			case <-lost:
			case <-changed:
			}
			timer.Stop()
			continue
		}
		// refresh serializes us with demand-driven reconnects. Each attempt
		// has its own deadline independent of any single application stream.
		call, cancel := context.WithTimeout(ctx, c.timeout()+5*time.Second)
		_, err := c.refresh(call, nil)
		cancel()
		if errors.Is(err, context.DeadlineExceeded) {
			c.mu.Lock()
			if !c.closed && !c.refreshing && !c.repair.retry.After(time.Now()) && (len(c.links) == 0 || !c.links[0].live() || !time.Now().Before(c.links[0].renew)) {
				if len(c.links) > 0 && c.links[0].live() && !c.links[0].renew.IsZero() {
					c.links[0].renew = time.Now().Add(min(time.Until(c.links[0].Expires)/2, 5*time.Second))
				} else {
					// A deadline must never make a withdrawn entrance usable again.
					c.removeAll()
					c.repair.backoff()
					c.wake()
				}
			}
			c.mu.Unlock()
		}
	}
}

// Health lets platform watchdogs keep the system adapter during transient
// loss. Revocation, invalid trust and expired configuration remain terminal.
func (c *Connection) Health(ctx context.Context) (api.Line, error) {
	c.mu.Lock()
	if err := c.valid(); err != nil {
		c.mu.Unlock()
		return api.Line{}, err
	}
	managed := c.repair.cancel != nil
	if managed && (len(c.links) == 0 || !c.links[0].live()) {
		c.mu.Unlock()
		return api.Line{}, nil
	}
	c.mu.Unlock()
	l, err := c.Connect(ctx)
	c.mu.Lock()
	defer c.mu.Unlock()
	if e := c.valid(); e != nil {
		return api.Line{}, e
	}
	if managed && err != nil && !permanent(err) {
		return api.Line{}, nil
	}
	for _, display := range c.snapshot.view.Lines {
		if display.ID == l.ID {
			l.Name = display.Name
			break
		}
	}
	return l, err
}
