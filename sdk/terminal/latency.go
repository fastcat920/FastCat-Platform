package terminal

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"maps"
	"sync"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/network/protocol"
	"fastcat.local/platform/sdk/client"
)

// The display list never contains physical endpoints or trust material.
// Polling only reads local progress and does not schedule OSS requests.
type latencySnapshot struct {
	Run     int                       `json:"run"`
	Running bool                      `json:"running"`
	Lines   map[string]client.Latency `json:"lines"`
	Network map[string]any            `json:"network,omitempty"`
}

type latencyRun struct {
	targets            []string
	requested, version string
	cancel             context.CancelFunc
	done               chan struct{}
	mu                 sync.Mutex
	snapshot           latencySnapshot
	published          map[string]client.Latency
	started, finished  time.Time
	pending            *api.Network
	err                error
}

// Engine.mu guards starting and disposing a run. The worker never takes
// Engine.mu. Join it before a native host can release its signing identity.
func (m *Engine) cancelLatency() {
	if r := m.latencies; r != nil {
		m.latencies = nil
		r.cancel()
		<-r.done
	}
}

func (m *Engine) lineLatencies(op string, b json.RawMessage) (any, error) {
	var input struct {
		Targets []string `json:"targets"`
		Version string   `json:"version"`
		Run     int      `json:"run"`
		Force   bool     `json:"force"`
	}
	if json.Unmarshal(b, &input) != nil {
		return nil, invalid
	}
	r := m.latencies
	if op != "latencyStart" {
		if r == nil || input.Run != r.snapshot.Run {
			return latencySnapshot{}, nil
		}
		if op == "latencyCancel" {
			select {
			case <-r.done:
			default:
				m.cancelLatency()
			}
			return latencySnapshot{}, nil
		}
		return m.readLatency(r)
	}
	if input.Targets != nil && len(input.Targets) == 0 {
		return nil, invalid
	}
	m.latencyID++
	if r != nil && !input.Force && input.Targets == nil && r.targets == nil {
		r.mu.Lock()
		reuse := r.version == input.Version && r.err == nil &&
			(r.snapshot.Running || time.Since(r.finished) < networkInterval)
		if reuse {
			// A dismissal from a previous view must not cancel its successor.
			r.snapshot.Run = m.latencyID
			r.pending = nil
		}
		r.mu.Unlock()
		if reuse {
			return m.readLatency(r)
		}
	}
	return m.startLatency(input.Version, input.Targets)
}

func (m *Engine) startLatency(version string, targets []string) (latencySnapshot, error) {
	m.cancelLatency()
	roots, err := m.roots(api.Network{})
	if err != nil {
		return latencySnapshot{}, err
	}
	until := time.Now().Add(20 * time.Second)
	if m.feed != nil && m.feed.Last.Expires < until.Unix() {
		until = time.Unix(m.feed.Last.Expires, 0)
	}
	ctx, cancel := context.WithDeadline(context.Background(), until)
	r := &latencyRun{targets: targets,
		started: time.Now(), requested: version, version: version, cancel: cancel, done: make(chan struct{}),
		snapshot: latencySnapshot{Run: m.latencyID, Running: true, Lines: make(map[string]client.Latency)},
	}
	m.latencies = r
	initial := r.snapshot
	initial.Lines = maps.Clone(initial.Lines)
	go r.measure(ctx, m.c, roots)
	return initial, nil
}

// Called under Engine.mu. Publish a changed list once, as soon as it is
// available. Do not roll back a newer sync that completed during the fetch.
func (m *Engine) readLatency(r *latencyRun) (latencySnapshot, error) {
	r.mu.Lock()
	if r.pending != nil && m.networkCache.checked.After(r.started) && m.networkCache.base == m.c.Base &&
		m.networkCache.view.Version != r.pending.Version {
		// The newer cache has names but no endpoints. Fetch a fresh list
		// under the same run ID instead of pushing a duplicate view to the UI.
		r.mu.Unlock()
		return m.startLatency(r.requested, r.targets)
	}
	defer r.mu.Unlock()
	out := r.snapshot
	if view := r.pending; view != nil {
		r.pending = nil
		m.rememberNetwork(*view, false)
		out.Network = publicNetwork(*view)
	}
	// Engine.Invoke serializes this immutable view. Avoid cloning all results
	// on every progress poll while a slow handshake is still pending.
	if r.published == nil {
		r.published = maps.Clone(out.Lines)
	}
	out.Lines = r.published
	return out, r.err
}

func (r *latencyRun) measure(ctx context.Context, c client.Client, roots *x509.CertPool) {
	defer close(r.done)
	defer r.cancel()
	fetch, stop := context.WithTimeout(ctx, 5*time.Second)
	n, _, err := c.NetworkIfChanged(fetch, "")
	stop()
	defer func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.err = err
		r.finished = time.Now()
		r.snapshot.Running = false
	}()
	if err != nil {
		return
	}
	if len(n.Trust) > 0 {
		roots, err = client.Trust(n.Trust).Pool()
		if err != nil {
			return
		}
	}
	r.mu.Lock()
	if n.Version != r.version {
		view := displayNetwork(n)
		r.pending = &view
		r.version = n.Version
	}
	r.mu.Unlock()
	// Only probe endpoints in the freshly authorized directory.
	lines := n.Lines
	if r.targets != nil {
		ids := make(map[string]bool, len(r.targets))
		for _, id := range r.targets {
			ids[id] = true
		}
		lines = nil
		for _, line := range n.Lines {
			if ids[line.ID] {
				lines = append(lines, line)
			}
		}
		if len(lines) == 0 {
			return
		}
	}
	client.MeasureLatencies(protocol.WithEntryLookup(ctx, c.EntryDNS), lines, roots, func(id string, result client.Latency) {
		r.mu.Lock()
		r.snapshot.Lines[id] = result
		r.published = nil
		r.mu.Unlock()
	})
}
