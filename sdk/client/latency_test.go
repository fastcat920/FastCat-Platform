package client

import (
	"context"
	"net"
	"testing"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/testenv"
	"fastcat.local/platform/network/protocol"
)

func TestLineLatency(t *testing.T) {
	const name = "route.test.invalid"
	cert, pool, err := testenv.Identity(name)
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
	ok, slow := peer.Addr().String(), blackhole.LocalAddr().String()
	lines := []api.Line{
		{ID: "timeout", Address: slow, ServerName: name},
		{ID: "fallback", Address: "bad-address", ServerName: name, Entrances: &api.Entrances{Fallback: []string{ok}}},
		{ID: "race", Address: slow, ServerName: name, Entrances: &api.Entrances{Race: true, Fallback: []string{ok}}},
		{ID: "rejected", Address: ok, ServerName: "incorrect.test.invalid"},
		{ID: "alias", Address: slow, ServerName: name, Entrances: &api.Entrances{Race: true, Fallback: []string{ok}}},
	}
	ctx, cancel := context.WithTimeout(t.Context(), 1500*time.Millisecond)
	defer cancel()
	report := map[string]Latency{}
	MeasureLatencies(ctx, lines, pool, func(id string, result Latency) {
		if _, dup := report[id]; dup {
			t.Errorf("duplicate %s", id)
		}
		if id == "timeout" && len(report) != 4 {
			t.Error("stalled peer blocked the other rows")
		}
		report[id] = result
	})
	if len(report) != 5 || report["alias"] != report["race"] || report["timeout"].Status != "timeout" || report["rejected"].Millis != 0 || report["rejected"].Status == "ok" {
		t.Fatal(report)
	}
	for _, id := range []string{"fallback", "race"} {
		if r := report[id]; r.Status != "ok" || r.Millis < 1 {
			t.Fatal(id, r)
		}
	}
	MeasureLatencies(ctx, lines, pool, func(id string, _ Latency) { t.Error("measured after cancellation", id) })
}

func TestProbeEquivalence(t *testing.T) {
	base := api.Line{ID: "a", ServerName: "test.invalid", Address: "A", Entrances: &api.Entrances{Fallback: []string{"B", "C"}}}
	alias := base
	alias.ID = "other"
	alias.Name = "other"
	alias.RateBP = 20000
	race, sni, order, primary := base, base, base, base
	race.Entrances = &api.Entrances{Race: true, Fallback: []string{"B", "C"}}
	sni.ServerName = "other.invalid"
	order.Entrances = &api.Entrances{Fallback: []string{"C", "B"}}
	primary.Address = "D"
	jobs := latencyJobs([]api.Line{base, race, sni, order, primary, alias})
	if len(jobs) != 5 || len(jobs[0].aliases) != 1 || jobs[0].aliases[0] != "other" {
		t.Fatal(jobs)
	}
}
