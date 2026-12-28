package client

import (
	"context"
	"time"
)

// NetworkInterval applies to all native front ends and the actual VPN process.
// The latter is independent of the UI (e.g. an Apple packet tunnel extension).
const NetworkInterval = 30 * time.Second

type networkCheck struct {
	done   chan struct{}
	cancel context.CancelFunc
	err    error
}

// PollNetwork shares one conditional read between foreground refreshes,
// watchdogs and the connected tunnel. A reconnect obtains its own mandatory
// fresh network + grant and is never delayed by a conditional read.
func (c *Connection) PollNetwork(ctx context.Context, force bool) error {
	c.mu.Lock()
	if err := c.valid(); err != nil {
		c.mu.Unlock()
		return err
	}
	if pending := c.poll; pending != nil {
		c.mu.Unlock()
		select {
		case <-pending.done:
			return pending.err
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	snapshot := c.snapshot
	if c.refreshing || len(c.links) == 0 || !c.links[0].live() || c.links[0].renew.IsZero() ||
		(!force && snapshot.base == c.API.Base && time.Since(snapshot.at) < NetworkInterval) {
		c.mu.Unlock()
		return nil
	}
	cl, gen := c.API, c.generation
	previous := snapshot.view.Version
	if snapshot.base != cl.Base {
		previous = ""
	}
	call, cancel := context.WithTimeout(ctx, 4*time.Second)
	check := &networkCheck{done: make(chan struct{}), cancel: cancel}
	c.poll = check
	c.workers.Add(1)
	c.mu.Unlock()
	defer c.workers.Done()
	defer cancel()

	n, changed, err := cl.NetworkIfChanged(call, previous)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.poll = nil
	defer close(check.done)
	switch validErr := c.valid(); {
	case validErr != nil:
		check.err = validErr
	case c.generation != gen || c.refreshing || c.snapshot.at != snapshot.at || c.API.Base != cl.Base:
		// A switch or a newer authoritative read won the race.
	case err != nil:
		check.err = err
		if permanent(err) {
			c.rejectLocked(err)
		}
	case changed:
		c.observeNetworkLocked(n)
	default:
		c.snapshot.at = time.Now()
	}
	return check.err
}

func (c *Connection) watchNetwork(ctx context.Context) {
	timer := time.NewTimer(NetworkInterval)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		_ = c.PollNetwork(ctx, false)
		c.mu.Lock()
		if c.valid() != nil {
			c.mu.Unlock()
			return
		}
		// Resume checks can shift the next deadline. When the API is down
		// or recovery is in progress do not spin on a stale timestamp.
		wait := time.Until(c.snapshot.at.Add(NetworkInterval))
		if wait <= 0 {
			wait = NetworkInterval
		}
		c.mu.Unlock()
		timer.Reset(wait)
	}
}
