// Package exit validates signed grants, enforces revocation and accounts bytes.
// The initial node only dials explicit operator-provisioned destinations.
package exit

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"fastcat.local/platform/network/internal/retrylog"
	"log"
	"net"
	"sync"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/network/protocol"
	"fastcat.local/platform/network/transit"
	"fastcat.local/platform/sdk/client"
	"github.com/quic-go/quic-go"
)

type DialFunc func(ctx context.Context, line, network, target string) (net.Conn, error)
type Node struct {
	bandwidth      map[string]int
	deviceRates    map[*quic.Conn]*deviceRate
	Remote         client.Client
	Public         ed25519.PublicKey
	Meter          *Ledger
	Dial           DialFunc
	AcceptLine     func(string) bool
	Poll, MaxStale time.Duration
	mu             sync.Mutex
	refresh        sync.Mutex
	updated        time.Time
	allowed        map[string]bool
	open           map[*quic.Conn]api.Claims
	failed         error
}

func Only(targets map[string]bool) DialFunc {
	return func(ctx context.Context, line, network, target string) (net.Conn, error) {
		if !targets[target] {
			return nil, errors.New("target not on allowlist")
		}
		return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, network, target)
	}
}

func (n *Node) sync(ctx context.Context) error { return n.refreshGrant(ctx, "") }

// Scheduled refreshes always check for revocations. A waiting registration
// can reuse the fresh grant fetched by another caller.
func (n *Node) refreshGrant(ctx context.Context, id string) error {
	n.refresh.Lock()
	defer n.refresh.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if id != "" {
		n.mu.Lock()
		ok := n.allowed[id] && time.Since(n.updated) < n.MaxStale
		n.mu.Unlock()
		if ok {
			return nil
		}
	}
	var state api.Snapshot
	if e := n.Remote.Do(ctx, "GET", "/v1/agent/state", nil, &state); e != nil {
		return e
	}
	allowed := make(map[string]bool, len(state.Active))
	for _, id := range state.Active {
		allowed[id] = true
	}
	n.mu.Lock()
	n.updated = time.Now()
	n.allowed = allowed
	n.bandwidth = state.Bandwidth
	var closing []*quic.Conn
	for c, g := range n.open {
		if !allowed[g.ID] {
			closing = append(closing, c)
		} else if budget := n.deviceRates[c]; budget != nil {
			budget.set(state.Bandwidth[g.ID])
		}
	}
	n.mu.Unlock()
	for _, c := range closing {
		c.CloseWithError(3, "revoked")
	}
	return nil
}
func (n *Node) register(ctx context.Context, c *quic.Conn, g api.Claims) error {
	for attempt := range 2 {
		n.mu.Lock()
		if n.failed != nil || time.Until(time.Unix(g.Expires, 0)) <= 0 {
			n.mu.Unlock()
			return api.Denied
		}
		if n.allowed[g.ID] && time.Since(n.updated) < n.MaxStale {
			n.open[c] = g
			n.mu.Unlock()
			return nil
		}
		n.mu.Unlock()
		if attempt == 0 {
			if e := n.refreshGrant(ctx, g.ID); e != nil {
				return e
			}
		}
	}
	return api.Denied
}
func (n *Node) Run(ctx context.Context, l *quic.Listener) error {
	defer l.Close()
	if len(n.Public) != ed25519.PublicKeySize || n.Remote.Agent == "" || n.Meter == nil || n.Dial == nil {
		return errors.New("invalid agent setup")
	}
	if n.Poll <= 0 {
		n.Poll = 5 * time.Second
	}
	if n.MaxStale <= 0 {
		n.MaxStale = 5 * time.Minute
	}
	n.mu.Lock()
	n.open = map[*quic.Conn]api.Claims{}
	n.mu.Unlock()
	if e := n.sync(ctx); e != nil {
		return e
	}
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer func() {
		cancel()
		wg.Wait()
		finish, stop := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer stop()
		if err := n.Meter.Flush(finish); err != nil {
			log.Printf("pending final usage (%T)", err)
		}
	}()

	wg.Go(func() {
		failures := retrylog.New("agent refresh failed")
		defer failures.Flush()
		ticker := time.NewTicker(n.Poll)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := n.sync(ctx); err != nil && ctx.Err() == nil {
					if errors.Is(err, api.Error{Code: "unauthorized"}) {
						cancel()
						return
					}
					failures.Observe(err)
				} else {
					failures.Flush()
				}
			}
		}
	})
	wg.Go(func() {
		failures := retrylog.New("retry pending usage")
		defer failures.Flush()
		t := time.NewTicker(n.Poll)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if e := n.Meter.Flush(ctx); ctx.Err() == nil {
					failures.Observe(e)
				}
			}
		}
	})
	slots := make(chan struct{}, 512)
	for {
		c, e := l.Accept(ctx)
		if e != nil {
			if ctx.Err() != nil {
				return nil
			}
			return e
		}
		select {
		case slots <- struct{}{}:
			wg.Go(func() { defer func() { <-slots }(); n.handle(ctx, c) })
		default:
			c.CloseWithError(4, "capacity")
		}
	}
}
func (n *Node) handle(ctx context.Context, c *quic.Conn) {
	defer c.CloseWithError(0, "closed")
	var budget *deviceRate
	defer func() {
		n.mu.Lock()
		delete(n.open, c)
		delete(n.deviceRates, c)
		n.mu.Unlock()
		if budget != nil {
			budget.release()
		}
	}()
	var grant api.Claims
	var probe api.ProbePermit
	var permit []byte
	id, e := protocol.Accept(ctx, c, func(ctx context.Context, token []byte, hash [32]byte) (protocol.Identity, error) {
		if api.IsProbe(token) {
			p, err := api.VerifyProbe(token, n.Public, n.Remote.Agent, time.Now())
			if err != nil || p.Key != hex.EncodeToString(hash[:]) || n.AcceptLine == nil || !n.AcceptLine(p.PolicyID()) || !n.Available() {
				return protocol.Identity{}, api.Denied
			}
			probe, permit = p, token
			return protocol.Identity{Subject: "diagnostics", Device: p.Key, Line: p.Line, Expires: time.Unix(p.Expires, 0)}, nil
		}
		g, e := api.Verify(token, n.Public, n.Remote.Agent, hex.EncodeToString(hash[:]), time.Now())
		if e != nil {
			return protocol.Identity{}, e
		}
		if n.AcceptLine != nil && !n.AcceptLine(g.PolicyID()) {
			return protocol.Identity{}, api.Denied
		}
		if e = n.register(ctx, c, g); e != nil {
			return protocol.Identity{}, e
		}
		grant = g
		return protocol.Identity{Device: g.Device, Subject: g.Account, Line: g.Line, Expires: time.Unix(g.Expires, 0)}, nil
	})
	if e != nil {
		return
	}
	lifetime, stop := context.WithDeadline(ctx, id.Expires)
	defer stop()
	done := context.AfterFunc(lifetime, func() { c.CloseWithError(3, "expired") })
	defer done()
	onClose := context.AfterFunc(c.Context(), stop)
	defer onClose()
	if permit != nil {
		// Never enter the arbitrary target stream handler for a check.
		n.diagnose(lifetime, c, probe, permit)
		return
	}
	n.mu.Lock()
	if n.deviceRates == nil {
		n.deviceRates = make(map[*quic.Conn]*deviceRate)
	}
	budget = acquireDeviceRate(deviceRateKey{panel: n.Remote.Base, account: grant.Account, device: grant.Device}, n.bandwidth[grant.ID])
	n.deviceRates[c] = budget
	n.mu.Unlock()
	var wg sync.WaitGroup
	defer wg.Wait()
	defer func() { stop(); c.CloseWithError(0, "end") }()
	for {
		s, e := c.AcceptStream(lifetime)
		if e != nil {
			return
		}
		wg.Go(func() { n.pipe(lifetime, c, s, grant, budget) })
	}
}

func (n *Node) pipe(ctx context.Context, c *quic.Conn, s *quic.Stream, g api.Claims, budget *deviceRate) {
	defer s.Close()
	defer s.CancelRead(0)
	network, target, e := protocol.Target(s)
	if e != nil {
		return
	}
	remote, e := n.Dial(ctx, g.PolicyID(), network, target)
	if e != nil {
		_, _ = s.Write([]byte{0})
		return
	}
	defer remote.Close()
	stop := context.AfterFunc(ctx, func() { remote.Close() })
	defer stop()
	if _, e = s.Write([]byte{1}); e != nil {
		return
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var mu sync.Mutex
	var up, down int64
	persist := func() {
		mu.Lock()
		sent, received := up, down
		up, down = 0, 0
		mu.Unlock()
		if sent == 0 && received == 0 {
			return
		}
		if err := n.Meter.record(g.ID, g.Entrance, sent, received); err != nil {
			mu.Lock()
			up += sent
			down += received
			mu.Unlock()
			n.mu.Lock()
			n.failed = err
			n.mu.Unlock()
			c.CloseWithError(5, "meter unavailable")
			log.Printf("stop accepting traffic: usage spool unavailable (%T)", err)
			return
		}
	}
	count := func(out bool, size int) {
		mu.Lock()
		defer mu.Unlock()
		if out {
			up += int64(size)
		} else {
			down += int64(size)
		}
	}
	defer persist()
	finish := make(chan struct{}, 2)
	go func() {
		defer func() { finish <- struct{}{} }()
		lease := transit.Borrow(network == "udp", true)
		defer lease.Release()
		scratch := lease.Bytes()
		var frames protocol.FrameLease
		defer frames.Release()
		for {
			b := scratch
			var size int
			var err error
			if network == "udp" {
				b, err = frames.Read(s, scratch)
				if err == nil {
					size = len(b)
				}
			} else {
				size, err = s.Read(b)
			}
			if size > 0 {
				if !budget.wait(ctx, size, true) {
					return
				}
				remote.SetWriteDeadline(time.Now().Add(30 * time.Second))
				m, e := remote.Write(b[:size])
				count(true, m)
				if e != nil || m != size {
					remote.Close()
					return
				}
			}
			if err != nil {
				break
			}
		}
		if tcp, ok := remote.(interface{ CloseWrite() error }); ok {
			_ = tcp.CloseWrite()
		} else {
			_ = remote.SetReadDeadline(time.Now().Add(2 * time.Second))
		}
	}()
	go func() {
		defer func() { finish <- struct{}{} }()
		defer s.Close()
		reader := transit.NewReader(remote, network == "udp")
		defer reader.Release()
		for {
			remote.SetReadDeadline(time.Now().Add(90 * time.Second))
			b, e := reader.Read()
			size := len(b)
			if size > 0 {
				if !budget.wait(ctx, size, false) {
					return
				}
				s.SetWriteDeadline(time.Now().Add(30 * time.Second))
				if network == "udp" {
					if err := protocol.WritePacket(s, b[:size]); err != nil {
						return
					}
					count(false, size)
				} else {
					m, err := s.Write(b[:size])
					count(false, m)
					if err != nil {
						return
					}
				}
			}
			if e != nil {
				return
			}
		}
	}()
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for completed := 0; completed < 2; {
		select {
		case <-ctx.Done():
			remote.Close()
			s.CancelRead(0)
			s.CancelWrite(0)
			for completed < 2 {
				<-finish
				completed++
			}
			return
		case <-finish:
			completed++
			s.SetReadDeadline(time.Now().Add(10 * time.Second))
		case <-tick.C:
			persist()
		}
	}
}

// Active returns the current number of authorized QUIC sessions.
func (n *Node) Active() int64 { n.mu.Lock(); defer n.mu.Unlock(); return int64(len(n.open)) }
