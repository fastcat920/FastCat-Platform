// Package front forwards opaque QUIC packets to a single provisioned exit.
// End-to-end authentication and billing stay at that exit.
package front

import (
	"context"
	"errors"
	"fastcat.local/platform/network/transit"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

type Forwarder struct {
	PlainUDP                  bool
	Target                    string
	Peer                      *transit.Peer
	Capacity                  int
	lastTunnel                atomic.Pointer[TunnelDial]
	Idle                      time.Duration
	active                    atomic.Int64
	up, down, dropped, failed atomic.Uint64
}
type Stats struct {
	Active  int64  `json:"active"`
	Up      uint64 `json:"up"`
	Down    uint64 `json:"down"`
	Dropped uint64 `json:"dropped"`
	Failed  uint64 `json:"failed"`
}

func (f *Forwarder) Stats() Stats {
	return Stats{f.active.Load(), f.up.Load(), f.down.Load(), f.dropped.Load(), f.failed.Load()}
}

// TunnelDial measures just the TLS connection used by a local QUIC self-check.
type TunnelDial struct {
	Pending  bool
	Start    time.Time
	Duration time.Duration
	Err      error
}

func (f *Forwarder) TunnelSince(t time.Time) *TunnelDial {
	d := f.lastTunnel.Load()
	if d != nil && !d.Start.Before(t) {
		return d
	}
	return nil
}

type mapping struct{ send chan []byte }

func (f *Forwarder) Run(ctx context.Context, ln net.PacketConn) error {
	defer ln.Close()
	h, p, e := net.SplitHostPort(f.Target)
	if e != nil || h == "" || p == "" || p == "0" || f.Target == ln.LocalAddr().String() {
		return errors.New("invalid forward target")
	}
	limit, idle := f.Capacity, f.Idle
	if limit <= 0 {
		limit = 512
	}
	if idle <= 0 {
		idle = 75 * time.Second
	}
	ctx, cancel := context.WithCancel(ctx)
	closeListener := context.AfterFunc(ctx, func() { ln.Close() })
	defer closeListener()
	var mu sync.Mutex
	peers := map[string]*mapping{}
	var wg sync.WaitGroup
	defer wg.Wait()
	defer cancel()
	b := make([]byte, 65535)
	for {
		n, src, e := ln.ReadFrom(b)
		if e != nil {
			if ctx.Err() != nil {
				return nil
			}
			return e
		}
		if n < 1 || n > 65507 {
			f.dropped.Add(1)
			continue
		}
		key := src.String()
		mu.Lock()
		m := peers[key]
		if m == nil {
			// A new QUIC path must begin with a full-size long-header Initial.
			if len(peers) >= limit || !f.PlainUDP && (n < 1200 || b[0]&0xc0 != 0xc0) {
				f.dropped.Add(1)
				mu.Unlock()
				continue
			}
			m = &mapping{send: make(chan []byte, 32)}
			peers[key] = m
			f.active.Add(1)
			wg.Go(func() {
				defer func() { mu.Lock(); delete(peers, key); f.active.Add(-1); mu.Unlock() }()
				f.forward(ctx, ln, src, m, idle)
			})
		}
		select {
		case m.send <- append([]byte(nil), b[:n]...):
		default:
			f.dropped.Add(1)
		}
		mu.Unlock()
	}
}
func (f *Forwarder) forward(ctx context.Context, ln net.PacketConn, src net.Addr, m *mapping, idle time.Duration) {
	var upstream net.Conn
	var e error
	if f.Peer == nil {
		upstream, e = (&net.Dialer{Timeout: 4 * time.Second}).DialContext(ctx, "udp", f.Target)
	} else {
		var c net.Conn
		var pending *TunnelDial
		if a, ok := src.(*net.UDPAddr); ok && a.IP.IsLoopback() {
			pending = &TunnelDial{Start: time.Now(), Pending: true}
			f.lastTunnel.Store(pending)
		}
		c, e = f.Peer.Dial(ctx, transit.Tunnel, f.Target)
		if pending != nil {
			// A late completion must not replace a newer self-check.
			f.lastTunnel.CompareAndSwap(pending, &TunnelDial{Start: pending.Start, Duration: time.Since(pending.Start), Err: e})
		}
		if e == nil {
			upstream = transit.PacketConn{Conn: c}
		}
	}
	if e != nil {
		f.failed.Add(1)
		return
	}
	done := make(chan struct{})
	defer func() { upstream.Close(); <-done }()
	go func() {
		defer close(done)
		b := make([]byte, 65535)
		for {
			n, e := upstream.Read(b)
			if e != nil {
				if ctx.Err() == nil && !errors.Is(e, net.ErrClosed) {
					f.failed.Add(1)
				}
				return
			}
			if _, e = ln.WriteTo(b[:n], src); e != nil {
				return
			}
			f.down.Add(uint64(n))
		}
	}()
	timer := time.NewTimer(idle)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-done:
			return
		case <-timer.C:
			return
		case b := <-m.send:
			_ = upstream.SetWriteDeadline(time.Now().Add(5 * time.Second))
			if _, e = upstream.Write(b); e != nil {
				f.failed.Add(1)
				return
			}
			f.up.Add(uint64(len(b)))
			timer.Reset(idle)
		}
	}
}
