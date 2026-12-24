package client

import (
	"context"
	"crypto/x509"
	"sync"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/racing"
	"fastcat.local/platform/network/protocol"
	"github.com/quic-go/quic-go"
)

// Latency describes a verified QUIC handshake, not an authorized session
// or a request to a website. Failed attempts have no usable duration.
type Latency struct {
	Status string `json:"status"`
	Millis int64  `json:"ms,omitempty"`
}

func lineLatency(ctx context.Context, line api.Line, roots *x509.CertPool) Latency {
	addresses, delay := entranceOrder(line)
	start := time.Now()
	closePeer := func(c *quic.Conn) { _ = c.CloseWithError(0, "latency") }
	conn, err := racing.First(ctx, addresses, delay, func(ctx context.Context, addr string) (*quic.Conn, error) {
		conn, err := protocol.DialPeer(ctx, addr, line.ServerName, roots, nil)
		if err != nil {
			return nil, err
		}
		state := conn.ConnectionState()
		if !state.SupportsDatagrams.Remote || state.TLS.NegotiatedProtocol != protocol.ALPN {
			closePeer(conn)
			return nil, protocol.ErrRejected
		}
		return conn, nil
	}, closePeer)
	if err != nil {
		return Latency{Status: classify(err)}
	}
	defer closePeer(conn)
	return Latency{Status: "ok", Millis: max(1, time.Since(start).Milliseconds())}
}

// MeasureLatencies reports each completed line independently. It never obtains
// a grant, sends application data or changes the active connection. emit is
// called serially even when several handshakes finish together.
func MeasureLatencies(ctx context.Context, lines []api.Line, roots *x509.CertPool, emit func(string, Latency)) {
	var wg sync.WaitGroup
	var mu sync.Mutex
	next := 0
	for range min(len(lines), 6) {
		wg.Go(func() {
			for ctx.Err() == nil {
				mu.Lock()
				if next >= len(lines) {
					mu.Unlock()
					return
				}
				line := lines[next]
				next++
				mu.Unlock()
				child, cancel := context.WithTimeout(ctx, 5*time.Second)
				result := lineLatency(child, line, roots)
				cancel()
				mu.Lock()
				emit(line.ID, result)
				mu.Unlock()
			}
		})
	}
	wg.Wait()
}
