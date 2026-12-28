package terminal

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/testenv"
	"fastcat.local/platform/network/protocol"
	"fastcat.local/platform/sdk/client"
)

func latencyCall(t *testing.T, m *Engine, op string, args any) latencySnapshot {
	t.Helper()
	b, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	raw := m.Invoke(op, string(b))
	var s latencySnapshot
	if err = json.Unmarshal([]byte(raw), &s); err != nil || strings.Contains(raw, `"error"`) || strings.Contains(raw, "127.0.0.1") ||
		strings.Contains(raw, ".invalid") || strings.Contains(raw, "fallback") || strings.Contains(raw, "trust") {
		t.Fatalf("unexpected %s response: %s", op, raw)
	}
	return s
}

func waitLatency(t *testing.T, m *Engine, s latencySnapshot, stop func(latencySnapshot) bool) latencySnapshot {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !stop(s) {
		if time.Now().After(deadline) || !s.Running {
			t.Fatalf("missing progress: %+v", s)
		}
		time.Sleep(5 * time.Millisecond)
		s = latencyCall(t, m, "latencyState", map[string]int{"run": s.Run})
	}
	return s
}

func TestLatencyProgress(t *testing.T) {
	const name = "latency.test.invalid"
	cert, _, err := testenv.Identity(name)
	if err != nil {
		t.Fatal(err)
	}
	peer, stop, err := protocol.ListenManaged("127.0.0.1:0", cert)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	blackhole, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer blackhole.Close()
	var calls, mode atomic.Int32
	first, second := api.Hash([]byte("first")), api.Hash([]byte("second"))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != "GET" || r.URL.Path != "/v1/client/network" || r.Header.Get("Authorization") != "Bearer local" {
			t.Error("latency must only fetch the authenticated list")
		}
		n := api.Network{Version: first, Lines: []api.Line{{ID: "a", Name: "Alpha", Address: peer.Addr().String(), ServerName: name}}}
		switch mode.Load() {
		case 1:
			n.Version = second
			n.Lines = append(n.Lines, api.Line{ID: "b", Name: "Beta", Address: peer.Addr().String(), ServerName: name})
			n.Lines[0].Name = "Renamed"
			n.Lines = append(n.Lines, api.Line{ID: "slow", Name: "Slow", Address: blackhole.LocalAddr().String(), ServerName: name})
		case 2:
			w.WriteHeader(http.StatusUnauthorized)
			json.NewEncoder(w).Encode(api.Error{Code: "unauthorized"})
			return
		case 3:
			http.Error(w, "retry", http.StatusServiceUnavailable)
			return
		}
		json.NewEncoder(w).Encode(n)
	}))
	defer server.Close()
	m := &Engine{options: config{Root: cert.Certificate[0]}, c: client.Client{Token: "local", Base: server.URL, HTTP: server.Client()}}
	defer m.Close()
	m.sess.PreferredLine = "a"
	start := func(version string, force bool) latencySnapshot {
		return latencyCall(t, m, "latencyStart", map[string]any{"version": version, "force": force})
	}
	done := func(s latencySnapshot) bool { return !s.Running }
	result := waitLatency(t, m, start(first, false), done)
	if result.Lines["a"].Millis < 1 || result.Network != nil || calls.Load() != 1 {
		t.Fatal("missing initial measurement", result)
	}
	cached := start(first, false)
	if cached.Running || cached.Run == result.Run || cached.Lines["a"] != result.Lines["a"] || calls.Load() != 1 {
		t.Fatal("completed cache missed")
	}
	m.latencies.mu.Lock()
	m.latencies.finished = time.Now().Add(-networkInterval - time.Second)
	m.latencies.mu.Unlock()
	waitLatency(t, m, start(first, false), done)
	if calls.Load() != 2 {
		t.Fatal("stale cache")
	}
	mode.Store(1)
	updated := waitLatency(t, m, start(first, true), func(s latencySnapshot) bool { return s.Network != nil })
	if updated.Network["version"] != second || !updated.Running || m.networkCache.view.Version != second ||
		m.networkCache.view.Lines[0].Address != "" || m.sess.PreferredName != "Renamed" {
		t.Fatal("did not update the redacted list before the slow peer", updated)
	}
	next := start(second, false)
	if next.Run == updated.Run || next.Network != nil {
		t.Fatal("duplicate refresh")
	}
	old := map[string]int{"run": updated.Run}
	latencyCall(t, m, "latencyCancel", old)
	progress := waitLatency(t, m, next, func(s latencySnapshot) bool { return s.Lines["a"].Millis > 0 })
	if !progress.Running || calls.Load() != 3 {
		t.Fatal("late close interrupted the replacement", progress)
	}
	latest := map[string]int{"run": progress.Run}
	latencyCall(t, m, "latencyCancel", latest)
	if stale := latencyCall(t, m, "latencyState", latest); stale.Run != 0 || len(stale.Lines) > 0 || m.latencies != nil {
		t.Fatal("stale result")
	}
	if m.sess.PreferredLine != "a" || m.active != nil {
		t.Fatal("measurement changed selection")
	}
	scoped := waitLatency(t, m, latencyCall(t, m, "latencyStart", map[string]any{"version": second, "targets": []string{"a", "a", "missing"}}), done)
	if len(scoped.Lines) != 1 || scoped.Lines["a"].Millis < 1 {
		t.Fatal("unexpected targeted results", scoped)
	}
	group := waitLatency(t, m, latencyCall(t, m, "latencyStart", map[string]any{"version": second, "targets": []string{"a", "b"}}), done)
	if len(group.Lines) != 2 || group.Lines["b"].Millis < 1 {
		t.Fatal("unexpected group results", group)
	}
	mode.Store(0)
	waitLatency(t, m, start(second, false), done)
	if m.networkCache.view.Version != first || calls.Load() != 6 {
		t.Fatal("version mismatch kept stale measurements")
	}
	for _, test := range []struct {
		mode int32
		code string
	}{{3, "unavailable"}, {2, "unauthorized"}} {
		mode.Store(test.mode)
		raw := m.Invoke("latencyStart", `{"force":true}`)
		for i := 0; i < 300 && !strings.Contains(raw, `"error"`); i++ {
			var ref latencySnapshot
			if json.Unmarshal([]byte(raw), &ref) != nil || !ref.Running {
				t.Fatal(raw)
			}
			time.Sleep(5 * time.Millisecond)
			args, _ := json.Marshal(map[string]int{"run": ref.Run})
			raw = m.Invoke("latencyState", string(args))
		}
		if !strings.Contains(raw, test.code) || (m.c.Token == "") != (test.mode == 2) {
			t.Fatal("latency error handling", raw)
		}
	}
	if m.latencies != nil || m.networkCache.view.Version != "" {
		t.Fatal("revoked session retained measurements")
	}
}

// The foreground sync and a route sheet can request the list at the same
// time. If the older response arrives last, the sheet must not be reset to
// an identical visible version and left awaiting a change that never comes.
func TestLatencyOverlappingSync(t *testing.T) {
	latest := api.Network{Version: api.Hash([]byte("latest")), Lines: []api.Line{}}
	slow := make(chan struct{})
	ready := make(chan struct{})
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch calls.Add(1) {
		case 1:
			close(ready)
			select {
			case <-slow:
			case <-r.Context().Done():
				return
			}
			json.NewEncoder(w).Encode(api.Network{Version: api.Hash([]byte("old")), Lines: []api.Line{}})
		case 2, 3:
			json.NewEncoder(w).Encode(latest)
		default:
			t.Error("repeated refresh")
			http.Error(w, "retry", http.StatusServiceUnavailable)
		}
	}))
	defer server.Close()
	m := &Engine{c: client.Client{Token: "local", Base: server.URL, HTTP: server.Client()}}
	defer m.Close()
	s := latencyCall(t, m, "latencyStart", map[string]any{"version": latest.Version})
	select {
	case <-ready:
	case <-time.After(2 * time.Second):
		t.Fatal("no list lookup")
	}
	if got := m.Invoke("networkSync", `{"version":"`+latest.Version+`","force":true}`); got != `{"changed":false}` {
		t.Fatal(got)
	}
	close(slow)
	got := waitLatency(t, m, s, func(report latencySnapshot) bool { return !report.Running })
	if got.Run != s.Run || got.Network != nil || calls.Load() != 3 || m.networkCache.view.Version != latest.Version {
		t.Fatalf("stale network interfered with the visible list: %+v, calls=%d", got, calls.Load())
	}
}

func TestLatencyDismissDuringFetch(t *testing.T) {
	for _, op := range []string{"dismiss", "close"} {
		t.Run(op, func(t *testing.T) {
			ready, stopped := make(chan struct{}), make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				close(ready)
				<-r.Context().Done()
				close(stopped)
			}))
			defer server.Close()
			m := &Engine{c: client.Client{Token: "local", Base: server.URL, HTTP: server.Client()}}
			defer m.Close()
			start := latencyCall(t, m, "latencyStart", map[string]any{})
			select {
			case <-ready:
			case <-time.After(2 * time.Second):
				t.Fatal("no list lookup")
			}
			before := time.Now()
			if op == "dismiss" {
				latencyCall(t, m, "latencyCancel", map[string]int{"run": start.Run})
			} else {
				m.Close()
			}
			select {
			case <-stopped:
			case <-time.After(2 * time.Second):
				t.Fatal("request outlived sheet")
			}
			if m.latencies != nil || time.Since(before) > 2*time.Second {
				t.Fatal("pending lookup did not stop promptly")
			}
		})
	}
}
