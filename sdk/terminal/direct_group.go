package terminal

import (
	"context"
	"fastcat.local/platform/network/packet"
	"net"
	"sync"
)

// An old dial snapshot cannot register a new socket after global mode starts.
type directGroup struct {
	mu      sync.Mutex
	live    map[net.Conn]struct{}
	stopped bool
	pending map[*context.CancelFunc]struct{}
}

func (g *directGroup) stop() {
	if g == nil {
		return
	}
	g.mu.Lock()
	g.stopped = true
	for cancel := range g.pending {
		(*cancel)()
	}
	g.pending = nil
	old := g.live
	g.live = nil
	g.mu.Unlock()
	for c := range old {
		c.Close()
	}
}

// Cancel pending lookups and handshakes as well as established connections.
func (g *directGroup) dial(ctx context.Context, d *net.Dialer, network, target string) (packet.Pipe, error) {
	if g != nil {
		g.mu.Lock()
		if g.stopped {
			g.mu.Unlock()
			return nil, net.ErrClosed
		}
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(ctx)
		if g.pending == nil {
			g.pending = make(map[*context.CancelFunc]struct{})
		}
		g.pending[&cancel] = struct{}{}
		g.mu.Unlock()
		defer func() {
			cancel()
			g.mu.Lock()
			delete(g.pending, &cancel)
			g.mu.Unlock()
		}()
	}
	c, e := d.DialContext(ctx, network, target)
	if e != nil {
		return nil, e
	}
	return g.track(c)
}

func (g *directGroup) drop(c net.Conn) {
	if g == nil {
		return
	}
	g.mu.Lock()
	delete(g.live, c)
	g.mu.Unlock()
}

type localTCP struct {
	*net.TCPConn
	group *directGroup
}

func (c localTCP) Close() error { c.group.drop(c.TCPConn); return c.TCPConn.Close() }

type localUDP struct {
	packet.DirectUDP
	group *directGroup
}

func (c localUDP) Close() error      { c.group.drop(c.UDPConn); return c.UDPConn.Close() }
func (c localUDP) CloseWrite() error { return c.Close() }
func (g *directGroup) track(c net.Conn) (packet.Pipe, error) {
	if g != nil {
		g.mu.Lock()
		defer g.mu.Unlock()
		if g.stopped {
			c.Close()
			return nil, net.ErrClosed
		}
		if g.live == nil {
			g.live = make(map[net.Conn]struct{})
		}
		g.live[c] = struct{}{}
	}
	switch v := c.(type) {
	case *net.TCPConn:
		return localTCP{v, g}, nil
	case *net.UDPConn:
		return localUDP{packet.DirectUDP{UDPConn: v}, g}, nil
	}
	if g != nil {
		delete(g.live, c)
	}
	c.Close()
	return nil, invalid
}
