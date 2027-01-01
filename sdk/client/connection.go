package client

import (
	"cmp"
	"context"
	"crypto/x509"
	"errors"
	"net"
	"slices"
	"sync"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/network/protocol"
	"github.com/quic-go/quic-go"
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
	// Called under the connection lock. Must not call back into Connection.
	OnRouting     func(*api.ClientRouting)
	API           Client
	Roots         *x509.CertPool
	FallbackRoots *x509.CertPool
	Group, Line   string
	// Optional, immutable hints for the initial race. Never grant access.
	LatencyVersion string
	LatencyAt      time.Time
	Latencies      map[string]Latency
	Timeout        time.Duration
	IdleTimeout    time.Duration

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
	// Native signing keys must outlive all asynchronous transport work.
	workers  sync.WaitGroup
	repair   recovery
	snapshot networkSnapshot
	poll     *networkCheck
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

// LiveIdentity is a read-only diagnostic snapshot. It never triggers recovery
// or opens a new connection when the system tunnel is unavailable.
func (c *Connection) LiveIdentity() (id, name string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.valid() != nil || len(c.links) == 0 || !c.links[0].live() {
		return "", ""
	}
	return c.links[0].Line.ID, c.links[0].Line.Name
}

// SetEntryDNS changes only future connection attempts. Already verified
// sessions and in-flight handshakes keep their original network snapshot.
func (c *Connection) SetEntryDNS(resolve protocol.EntryLookup) {
	c.mu.Lock()
	c.API.EntryDNS = resolve
	c.mu.Unlock()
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
	if c.repair.fatal != nil {
		return c.repair.fatal
	}
	if !c.repair.until.IsZero() && !time.Now().Before(c.repair.until) {
		return ErrUnavailable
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
		c.repair.retry = time.Time{}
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
	c.repair.signal()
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
func (c *Connection) choose(ctx context.Context, cl Client, line, group string, failed api.Line, recovering bool, preferred string) (*Selection, *x509.CertPool, networkSnapshot, error) {
	var snapshot networkSnapshot
	n, err := cl.Network(ctx)
	if err != nil {
		return nil, nil, snapshot, err
	}
	snapshot = displaySnapshot(n, cl.Base)
	lines := candidates(n, line, group, failed)
	if len(lines) == 0 {
		return nil, nil, snapshot, SelectionError(n, line, group)
	}
	roots := c.Roots
	if roots == nil {
		roots, err = Trust(n.Trust).Pool()
		if err != nil {
			return nil, nil, snapshot, api.Error{Code: "invalid_trust"}
		}
		if roots == nil {
			roots = c.FallbackRoots
		}
	}
	if !recovering && preferred == "" && n.Version != "" && n.Version == c.LatencyVersion && time.Since(c.LatencyAt) < NetworkInterval {
		rank := func(line api.Line) int64 {
			v := c.Latencies[line.ID]
			if v.Status == "ok" && v.Millis > 0 {
				return v.Millis
			}
			return 1 << 60
		}
		slices.SortStableFunc(lines, func(a, b api.Line) int { return cmp.Compare(rank(a), rank(b)) })
	}
	initial := 3
	if recovering {
		initial = 6
	} else if preferred != "" {
		if i := slices.IndexFunc(lines, func(l api.Line) bool { return l.ID == preferred }); i >= 0 {
			lines[i], lines[0] = lines[0], lines[i]
			initial = 1
		}
	}
	next, err := cl.choose(ctx, lines, roots, "", c.timeout(), true, initial)
	if errors.Is(err, ErrUnavailable) && next != nil && len(next.Results) > 0 {
		// Propagate an explicit rejection of the device, even if it happens
		// between the authorized network read and the grant request.
		code := next.Results[0].Status
		if (code == "unauthorized" || code == "no_access") && !slices.ContainsFunc(next.Results, func(r Result) bool { return r.Status != code }) {
			err = api.Error{Code: code}
		}
	}
	// A completed round with no usable member is terminal for an explicit
	// group. A control-plane timeout (no snapshot) still uses normal backoff.
	if group != "" && errors.Is(err, ErrUnavailable) && ctx.Err() == nil {
		err = api.Error{Code: "group_unreachable"}
	}
	return next, roots, snapshot, err
}

// A single leader performs control I/O outside the lock. Waiters and the
// disconnect path can cancel promptly even if the control API stalls.
// Only transport idle timeouts may reuse another independently authorized
// connection. Never mask a peer close, grant renewal or withdrawn endpoint.
func eligibleStandby(primary, extra *link, cause error, now time.Time) bool {
	var idle *quic.IdleTimeoutError
	return errors.As(cause, &idle) && now.Before(primary.renew) && now.Before(extra.renew) &&
		extra.used <= protocol.StreamLimit-reserved && primary.Line.ID == extra.Line.ID &&
		primary.Line.Address == extra.Line.Address && primary.Line.ServerName == extra.Line.ServerName
}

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
		if len(c.links) > 1 && old.Conn.Context().Err() != nil && c.repair.until.IsZero() {
			for i := 1; i < len(c.links); i++ {
				extra := c.links[i]
				if !eligibleStandby(old, extra, context.Cause(old.Conn.Context()), time.Now()) || !extra.live() {
					continue
				}
				extra.stop()
				c.links[0] = extra
				c.links = slices.Delete(c.links, i, i+1)
				c.retire(old)
				c.repair.signal()
				c.wake()
				c.mu.Unlock()
				return extra, nil
			}
		}
		if time.Now().Before(c.repair.retry) {
			c.mu.Unlock()
			return nil, ErrUnavailable
		}
		if old != failed {
			failed = nil
		}
		if old != nil && (failed != nil || old.Conn.Context().Err() != nil && time.Now().Before(old.Expires)) {
			c.repair.failed = old.Line
			// A cancelled opener must not prevent the independent watcher
			// from retrying a timed-out path.
			old.renew = time.Time{}
		}
		avoid := c.repair.failed
		recovering := c.repair.cancel != nil && (!old.live() || old.renew.IsZero())
		// A single-entrance line skipped after its first failure can be
		// healthy again by the next retry, even if the others are still down.
		if c.repair.delay > 0 {
			avoid = api.Line{}
		}
		cl, gen, line, group := c.API, c.generation, c.Line, c.Group
		preferred := ""
		if old.live() && !old.renew.IsZero() && failed == nil {
			preferred = old.Line.ID
		}
		call, cancel := context.WithCancel(ctx)
		c.refreshing = true
		c.cancelRefresh = cancel
		c.workers.Add(1)
		c.mu.Unlock()
		next, roots, snapshot, err := c.choose(call, cl, line, group, avoid, recovering, preferred)
		c.workers.Done()
		cancel()
		c.mu.Lock()
		c.repair.signal()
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
		if snapshot.view.Version != "" {
			c.snapshot = snapshot
			if c.OnRouting != nil {
				c.OnRouting(snapshot.routing)
			}
		}
		if err == nil && ctx.Err() == nil {
			c.repair.clear()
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
		if permanent(err) {
			c.rejectLocked(err)
		} else if old != failed && old.live() && !old.renew.IsZero() && !errors.Is(err, ErrUnavailable) {
			old.renew = time.Now().Add(min(time.Until(old.Expires)/2, 30*time.Second))
			c.mu.Unlock()
			return old, nil
		} else {
			c.removeAll()
			c.repair.backoff()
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
	c.closed = true
	if c.poll != nil {
		c.poll.cancel()
	}
	if c.repair.cancel != nil {
		c.repair.cancel()
	}
	if c.cancelRefresh != nil {
		c.cancelRefresh()
	}
	if c.cancelGrowth != nil {
		c.cancelGrowth()
	}
	c.dropLinks()
	c.wake()
	c.mu.Unlock()
	// All positive Adds happen while holding mu, after checking closed.
	c.workers.Wait()
}
