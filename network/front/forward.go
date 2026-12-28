// Package front forwards opaque QUIC packets to a single provisioned exit.
// End-to-end authentication and billing stay at that exit.
package front

import (
	"context"
	"errors"
	"fastcat.local/platform/network/transit"
	"golang.org/x/net/ipv4"
	"net"
	"net/netip"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
)

// Bound live packet queues across all listeners in this Agent. This is
// separate from the per-listener cap and the bounded idle buffer caches.
const processQueueLimit = 128 << 20

var processQueued atomic.Int64

func reserveQueued(n int64) bool {
	if processQueued.Add(n) > processQueueLimit {
		processQueued.Add(-n)
		return false
	}
	return true
}

type Forwarder struct {
	queued                    atomic.Int64
	free                      chan []byte
	probes                    sync.Map // local probe socket -> context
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

// TrackProbe ties just this bound self-check socket to its short lifetime.
func (f *Forwarder) TrackProbe(ctx context.Context, addr net.Addr) func() {
	key := addr.(*net.UDPAddr).AddrPort()
	f.probes.Store(key, ctx)
	// A final padded QUIC packet may still be queued on the listener.
	return func() { time.AfterFunc(time.Second, func() { f.probes.CompareAndDelete(key, ctx) }) }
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
	peers := map[netip.AddrPort]*mapping{}
	f.free = make(chan []byte, 128)
	var wg sync.WaitGroup
	defer wg.Wait()
	defer cancel()
	read := packetReader(ln)
	for {
		b, src, e := read()
		n := len(b)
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
		key := src.AddrPort()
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
			lifetime := ctx
			if probe, ok := f.probes.Load(key); ok {
				lifetime = probe.(context.Context)
				if lifetime.Err() != nil {
					delete(peers, key)
					f.active.Add(-1)
					mu.Unlock()
					continue
				}
			}
			wg.Go(func() {
				defer func() {
					mu.Lock()
					delete(peers, key)
					f.active.Add(-1)
					close(m.send)
					mu.Unlock()
					for b := range m.send {
						f.recycle(b)
					}
				}()
				f.forward(lifetime, ln, src, m, idle)
			})
		}
		// This listener is the sole producer. Check capacity before copying.
		cost := int64(max(n, 1536))
		if len(m.send) == cap(m.send) || f.queued.Load()+cost > 16<<20 || !reserveQueued(cost) {
			f.dropped.Add(1)
		} else {
			var buf []byte
			if n <= 1536 {
				select {
				case buf = <-f.free:
				default:
					buf = make([]byte, 1536)
				}
			} else {
				buf = make([]byte, n)
			}
			copy(buf, b)
			f.queued.Add(int64(cap(buf)))
			m.send <- buf[:n]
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
		reader := transit.NewReader(upstream, true)
		defer reader.Release()
		for {
			b, e := reader.Read()
			n := len(b)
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
	var batch *ipv4.PacketConn
	var msgs [8]ipv4.Message
	var bufs [8][]byte
	if c, ok := upstream.(*net.UDPConn); ok && runtime.GOOS == "linux" {
		batch = ipv4.NewPacketConn(c)
		for i := range msgs {
			msgs[i].Buffers = bufs[i : i+1]
		}
	}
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
			if batch != nil && len(m.send) > 0 {
				count := 1 + min(len(m.send), len(msgs)-1)
				bufs[0] = b
				for i := 1; i < count; i++ {
					bufs[i] = <-m.send
				}
				for sent := 0; sent < count; {
					n, err := batch.WriteBatch(msgs[sent:count], 0)
					if err != nil || n <= 0 {
						f.failed.Add(1)
						for _, pending := range bufs[sent:count] {
							f.recycle(pending)
						}
						return
					}
					for i := sent; i < sent+n; i++ {
						f.up.Add(uint64(len(bufs[i])))
						f.recycle(bufs[i])
						bufs[i] = nil
					}
					sent += n
				}
				timer.Reset(idle)
				continue
			}
			_, e = upstream.Write(b)
			f.recycle(b)
			if e != nil {
				f.failed.Add(1)
				return
			}
			f.up.Add(uint64(len(b)))
			timer.Reset(idle)
		}
	}
}

// Batch only on Linux UDP sockets. A read never waits to fill the batch.
// Each buffer is borrowed until the next call. Preserve full-size datagrams.
func packetReader(ln net.PacketConn) func() ([]byte, *net.UDPAddr, error) {
	if c, ok := ln.(*net.UDPConn); ok && runtime.GOOS == "linux" {
		pc := ipv4.NewPacketConn(c)
		msgs := make([]ipv4.Message, 4)
		for i := range msgs {
			msgs[i].Buffers = [][]byte{make([]byte, 65535)}
		}
		i, n := 0, 0
		return func() ([]byte, *net.UDPAddr, error) {
			if i == n {
				var err error
				n, err = pc.ReadBatch(msgs, 0)
				if err != nil {
					return nil, nil, err
				}
				if n == 0 {
					return nil, nil, errors.New("empty UDP batch")
				}
				i = 0
			}
			m := msgs[i]
			i++
			return m.Buffers[0][:m.N], m.Addr.(*net.UDPAddr), nil
		}
	}
	buf := make([]byte, 65535)
	return func() ([]byte, *net.UDPAddr, error) {
		n, a, err := ln.ReadFrom(buf)
		if err != nil {
			return nil, nil, err
		}
		u, ok := a.(*net.UDPAddr)
		if !ok {
			return nil, nil, errors.New("expected UDP address")
		}
		return buf[:n], u, nil
	}
}

func (f *Forwarder) recycle(b []byte) {
	f.queued.Add(-int64(cap(b)))
	processQueued.Add(-int64(cap(b)))
	if cap(b) == 1536 {
		select {
		case f.free <- b[:cap(b)]:
		default:
		}
	}
}
