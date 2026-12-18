package client

import (
	"context"
	"crypto/x509"
	"errors"
	"net"
	"slices"
	"sync"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/network/protocol"
)

const (
	maxLinks     = 4
	reserved     = 2
	dataLimit    = maxLinks*protocol.StreamLimit - reserved
	capacityWait = 500 * time.Millisecond
)

var ErrCapacity = errors.New("connection pool at capacity")
var errClosed = errors.New("connection closed")

// One device and one selected line per generation. After a grant rotation
// old streams drain on their original transport, never receiving new opens.
type Connection struct {
	API           Client
	Roots         *x509.CertPool
	FallbackRoots *x509.CertPool
	Group, Line   string
	Timeout       time.Duration
	IdleTimeout   time.Duration

	mu                          sync.Mutex
	links                       []*link
	draining                    []*link
	validUntil, retryGrowth     time.Time
	generation                  uint64
	trust                       *x509.CertPool
	changed                     chan struct{}
	refreshing, growing, closed bool
	cancelRefresh, cancelGrowth context.CancelFunc
	stats                       Stats
}
type link struct {
	*Selection
	used, probes int
	idle         *time.Timer
	last         time.Time
}

type Stats struct {
	Connections int    `json:"connections"`
	Draining    int    `json:"draining"`
	Active      int    `json:"active"`
	Probes      int    `json:"probes"`
	Peak        int    `json:"peak"`
	Acquired    uint64 `json:"acquired"`
	Released    uint64 `json:"released"`
	Waits       uint64 `json:"waits"`
	Timeouts    uint64 `json:"timeouts"`
	Expansions  uint64 `json:"expansions"`
	Shrinks     uint64 `json:"shrinks"`
}

func (c *Connection) Stats() Stats {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.stats
	s.Connections = len(c.links)
	s.Draining = len(c.draining)
	return s
}
func (c *Connection) wake() {
	if c.changed != nil {
		close(c.changed)
		c.changed = nil
	}
}
func (c *Connection) watch() <-chan struct{} {
	if c.changed == nil {
		c.changed = make(chan struct{})
	}
	return c.changed
}
func (c *Connection) timeout() time.Duration {
	if c.Timeout > 0 {
		return c.Timeout
	}
	return 6 * time.Second
}
func (c *Connection) valid() error {
	if c.closed {
		return errClosed
	}
	if !c.validUntil.IsZero() && !time.Now().Before(c.validUntil) {
		return api.Error{Code: "config_expired"}
	}
	return nil
}
func (c *Connection) ApplyEndpoint(base string, expires time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	if c.API.Base != base {
		c.generation++
		if len(c.links) > 0 {
			c.links[0].renew = time.Time{}
		}
		if c.cancelRefresh != nil {
			c.cancelRefresh()
		}
		if c.cancelGrowth != nil {
			c.cancelGrowth()
		}
	}
	c.API.Base = base
	c.validUntil = expires
	c.wake()
}

func (l *link) live() bool {
	return l != nil && l.Conn.Context().Err() == nil && time.Now().Before(l.Expires)
}
func (l *link) stop() {
	if l.idle != nil {
		l.idle.Stop()
		l.idle = nil
	}
}
func (c *Connection) retire(l *link) {
	l.stop()
	if l.used == 0 || !l.live() {
		l.Close()
		return
	}
	// Bound draining sockets even during repeated network changes.
	if len(c.draining) >= maxLinks {
		c.draining[0].Close()
		c.draining = slices.Delete(c.draining, 0, 1)
	}
	c.draining = append(c.draining, l)
}
func (c *Connection) removeAll() {
	for _, l := range c.links {
		c.retire(l)
	}
	c.links = nil
	if c.cancelGrowth != nil {
		c.cancelGrowth()
	}
}
func (c *Connection) choose(ctx context.Context, cl Client, failed *link) (*Selection, *x509.CertPool, error) {
	n, err := cl.Network(ctx)
	if err != nil {
		return nil, nil, err
	}
	lines := Members(n, c.Group)
	if c.Line != "" {
		lines = slices.DeleteFunc(lines, func(l api.Line) bool { return l.ID != c.Line })
	}
	if failed != nil && len(lines) > 1 {
		lines = slices.DeleteFunc(lines, func(l api.Line) bool { return l.ID == failed.Line.ID })
	}
	if len(lines) == 0 {
		return nil, nil, ErrUnavailable
	}
	roots := c.Roots
	if roots == nil {
		roots, err = Trust(n.Trust).Pool()
		if err != nil {
			return nil, nil, api.Error{Code: "invalid_trust"}
		}
		if roots == nil {
			roots = c.FallbackRoots
		}
	}
	next, err := cl.Choose(ctx, lines, roots, "", c.timeout())
	return next, roots, err
}

// A single leader performs control I/O outside the lock. Waiters and the
// disconnect path can cancel promptly even if the control API stalls.
func (c *Connection) refresh(ctx context.Context, failed *link) (*link, error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		c.mu.Lock()
		if err := c.valid(); err != nil {
			c.mu.Unlock()
			return nil, err
		}
		var old *link
		if len(c.links) > 0 {
			old = c.links[0]
		}
		if old != failed && old.live() && time.Now().Before(old.renew) {
			c.mu.Unlock()
			return old, nil
		}
		if c.refreshing {
			changed := c.watch()
			c.mu.Unlock()
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-changed:
				continue
			}
		}
		if old != failed {
			failed = nil
		}
		cl, gen := c.API, c.generation
		call, cancel := context.WithCancel(ctx)
		c.refreshing = true
		c.cancelRefresh = cancel
		c.mu.Unlock()
		next, roots, err := c.choose(call, cl, failed)
		cancel()
		c.mu.Lock()
		c.refreshing = false
		c.cancelRefresh = nil
		c.wake()
		if e := c.valid(); e != nil {
			c.mu.Unlock()
			next.Close()
			return nil, e
		}
		if gen != c.generation {
			c.mu.Unlock()
			next.Close()
			continue
		}
		if err == nil && ctx.Err() == nil {
			c.removeAll()
			next.renew = next.Expires.Add(-time.Until(next.Expires) / 4)
			active := &link{Selection: next}
			c.links = []*link{active}
			c.trust = roots
			c.retryGrowth = time.Time{}
			c.mu.Unlock()
			return active, nil
		}
		next.Close()
		if ctx.Err() != nil {
			c.mu.Unlock()
			return nil, ctx.Err()
		}
		var denial api.Error
		if errors.As(err, &denial) || errors.Is(err, ErrUnavailable) {
			c.removeAll()
		} else if old != failed && old.live() && !old.renew.IsZero() {
			old.renew = time.Now().Add(min(time.Until(old.Expires)/2, 30*time.Second))
			c.mu.Unlock()
			return old, nil
		}
		c.mu.Unlock()
		return nil, err
	}
}

func (c *Connection) Connect(ctx context.Context) (api.Line, error) {
	l, err := c.refresh(ctx, nil)
	if err != nil {
		return api.Line{}, err
	}
	return l.Line, nil
}

func (c *Connection) open(ctx context.Context, network, target string, probe bool) (*protocol.TrackedStream, error) {
	var failed *link
	for attempt := 0; ; attempt++ {
		l, err := c.acquire(ctx, failed, probe)
		if err != nil {
			return nil, err
		}
		call, cancel := context.WithTimeout(ctx, c.timeout())
		s, err := protocol.Open(call, l.Conn, network, target)
		var ne net.Error
		timedOut := errors.Is(call.Err(), context.DeadlineExceeded) || errors.As(err, &ne) && ne.Timeout()
		cancel()
		if err == nil {
			return protocol.Track(s, l.Conn.Context(), l.Line.ID, func() { c.release(l, probe) }), nil
		}
		c.release(l, probe)
		if attempt > 0 || ctx.Err() != nil || (l.Conn.Context().Err() == nil && !timedOut) {
			return nil, err
		}
		// Only replay the open, never replay application bytes.
		failed = l
		c.mu.Lock()
		if i := slices.Index(c.links, l); i > 0 {
			c.links = slices.Delete(c.links, i, i+1)
			c.retire(l)
			c.wake()
		}
		c.mu.Unlock()
	}
}
func (c *Connection) Open(ctx context.Context, network, target string) (*protocol.TrackedStream, error) {
	return c.open(ctx, network, target, false)
}
func (c *Connection) OpenProbe(ctx context.Context, network, target string) (*protocol.TrackedStream, error) {
	return c.open(ctx, network, target, true)
}
func (c *Connection) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	if c.cancelRefresh != nil {
		c.cancelRefresh()
	}
	if c.cancelGrowth != nil {
		c.cancelGrowth()
	}
	for _, l := range c.links {
		l.stop()
		l.Close()
	}
	for _, l := range c.draining {
		l.Close()
	}
	c.links = nil
	c.draining = nil
	c.wake()
}
