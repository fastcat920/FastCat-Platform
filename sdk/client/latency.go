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
	if ctx.Err() != nil {
		return
	}
	jobs := latencyJobs(lines)
	var wg sync.WaitGroup
	var mu sync.Mutex
	next := 0
	for range min(len(jobs), 6) {
		wg.Go(func() {
			for ctx.Err() == nil {
				mu.Lock()
				if next >= len(jobs) {
					mu.Unlock()
					return
				}
				job := jobs[next]
				line := lines[job.index]
				next++
				mu.Unlock()
				child, cancel := context.WithTimeout(ctx, 5*time.Second)
				result := lineLatency(child, line, roots)
				cancel()
				mu.Lock()
				emit(line.ID, result)
				for _, id := range job.aliases {
					emit(id, result)
				}
				mu.Unlock()
			}
		})
	}
	wg.Wait()
}

// A handshake verifies an endpoint, not a grant. Only share within this
// measurement run and with exactly the same SNI, order and racing policy.
type latencyJob struct {
	index   int
	aliases []string
}

func latencyJobs(lines []api.Line) []latencyJob {
	type target struct {
		address, server string
		race            bool
		count           int
		fallback        [8]string
	}
	byTarget := make(map[target]int, len(lines))
	jobs := make([]latencyJob, 0, len(lines))
	for i, line := range lines {
		key := target{address: line.Address, server: line.ServerName}
		if opts := line.Entrances; opts != nil {
			key.race = opts.Race
			key.count = copy(key.fallback[:], opts.Fallback)
		}
		if j, ok := byTarget[key]; ok {
			jobs[j].aliases = append(jobs[j].aliases, line.ID)
			continue
		}
		byTarget[key] = len(jobs)
		jobs = append(jobs, latencyJob{index: i})
	}
	return jobs
}
