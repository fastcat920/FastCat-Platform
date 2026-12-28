// Package desktopvpn moves packets between a user-authorized desktop adapter
// and the same dual-stack engine used by VpnService and PacketTunnelProvider.
package desktopvpn

import (
	"errors"
	"io"
	"sync"
	"sync/atomic"

	"fastcat.local/platform/network/packet"
)

var ErrUnavailable = errors.New("a managed FastCat adapter is required")

type Session struct {
	handle                  io.ReadWriteCloser
	stack                   *packet.Stack
	once                    sync.Once
	workers                 sync.WaitGroup
	stopped                 atomic.Bool
	sent, received, dropped atomic.Uint64
}
type Stats struct {
	Up      uint64 `json:"sent_packets"`
	Down    uint64 `json:"received_packets"`
	Dropped uint64 `json:"invalid_packets"`
}

func (s *Session) Stats() Stats { return Stats{s.sent.Load(), s.received.Load(), s.dropped.Load()} }
func (s *Session) Live() bool   { return !s.stopped.Load() }
func (s *Session) shutdown() {
	s.once.Do(func() {
		s.stopped.Store(true)
		_ = s.handle.Close()
		s.stack.Close()
	})
}
func (s *Session) Close() { s.shutdown(); s.workers.Wait() }

// Start consumes a stack even on failure. It never falls back to forwarding
// unprotected traffic when an adapter or its required permissions are absent.
func Start(stack *packet.Stack) (*Session, error) {
	return StartMode(stack, false)
}
func StartMode(stack *packet.Stack, full bool) (*Session, error) {
	open := openAdapter
	if full {
		open = openFull
	}
	d, e := open()
	if e != nil {
		stack.Close()
		return nil, e
	}
	return pump(d, stack), nil
}
func pump(d io.ReadWriteCloser, stack *packet.Stack) *Session {
	s := &Session{handle: d, stack: stack}
	s.workers.Go(func() {
		defer s.shutdown()
		b := make([]byte, 65535)
		for {
			n, e := d.Read(b)
			if e != nil || n == 0 {
				return
			}
			if !stack.Write(b[:n]) {
				s.dropped.Add(1)
				continue
			}
			s.sent.Add(1)
		}
	})
	s.workers.Go(func() {
		defer s.shutdown()
		buf := make([]byte, packet.MTU)
		for {
			b := buf[:stack.ReadInto(buf, true)]
			if len(b) == 0 {
				return
			}
			n, e := d.Write(b)
			if e != nil || n != len(b) {
				return
			}
			s.received.Add(1)
		}
	})
	return s
}
