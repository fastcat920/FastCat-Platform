package client

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"fastcat.local/platform/api"
)

func TestRepairSelection(t *testing.T) {
	first := api.Line{ID: "one", Address: "a", ServerName: "exit", Entrances: &api.Entrances{Race: true, Fallback: []string{"b", "c"}}}
	n := api.Network{Lines: []api.Line{first, {ID: "two", Address: "d"}}, Groups: []api.Group{{ID: "fixed", Lines: []string{"one"}}}}
	for _, tc := range []struct {
		failed, first string
		other         []string
	}{{"a", "b", []string{"c", "a"}}, {"b", "a", []string{"c", "b"}}, {"c", "a", []string{"b", "c"}}} {
		failed := api.Line{ID: "one", Address: tc.failed, ServerName: "exit"}
		lines := candidates(n, "one", "", failed)
		if len(lines) != 1 || lines[0].Address != tc.first || lines[0].Entrances.Race || !slices.Equal(lines[0].Entrances.Fallback, tc.other) {
			t.Fatal("bad failover order")
		}
		if !eligible(lines, failed) || eligible(lines, api.Line{ID: failed.ID, Address: failed.Address, ServerName: "other"}) {
			t.Fatal("wrong endpoint identity")
		}
		if len(candidates(n, "", "fixed", failed)) != 1 || len(candidates(n, "", "absent", failed)) != 0 {
			t.Fatal("left selected group")
		}
	}
	if n.Lines[0].Address != "a" || !first.Entrances.Race || !slices.Equal(first.Entrances.Fallback, []string{"b", "c"}) {
		t.Fatal("modified subscription")
	}
	n.Lines[0].Entrances = nil
	if v := candidates(n, "", "", first); len(v) != 1 || v[0].ID != "two" {
		t.Fatal("single endpoint failed")
	}
	if v := candidates(n, "one", "", first); len(v) != 1 || v[0].ID != "one" {
		t.Fatal("left manual line")
	}
}

func TestRecoveryBounds(t *testing.T) {
	var attempts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		http.Error(w, "unavailable", 503)
	}))
	defer server.Close()
	_, cancel := context.WithCancel(t.Context())
	c := &Connection{API: Client{Base: server.URL}, repair: recovery{cancel: cancel}}
	defer c.Close()
	for i := 0; i < 20; i++ {
		if _, err := c.Connect(t.Context()); err == nil {
			t.Fatal("invalid recovery")
		}
	}
	if attempts.Load() != 1 || !c.Recovering() {
		t.Fatal("no retry protection", attempts.Load())
	}
	if _, err := c.Health(t.Context()); err != nil {
		t.Fatal("lost tunnel during grace")
	}
	until := c.repair.until
	for _, d := range []int{2, 4, 8, 8, 8} {
		c.repair.backoff()
		if c.repair.delay != time.Duration(d)*time.Second || c.repair.until != until {
			t.Fatal("unbounded delay")
		}
	}
	c.repair.until = time.Now().Add(-time.Second)
	if _, err := c.Health(t.Context()); !errors.Is(err, ErrUnavailable) {
		t.Fatal("missed retry limit")
	}
	c.repair.clear()
	c.repair.fatal = api.Error{Code: "unauthorized"}
	if _, err := c.Health(t.Context()); !permanent(err) {
		t.Fatal("did not stop at denial")
	}
}

func TestOldGroupPin(t *testing.T) {
	n := api.Network{Lines: []api.Line{{ID: "one"}, {ID: "two"}}}
	if got := Members(n, "two"); len(got) != 1 || got[0].ID != "two" {
		t.Fatal("alias escaped its line")
	}
	if got := Members(n, "gone"); len(got) != 0 {
		t.Fatal("withdrawn line was offered")
	}
	n.Groups = []api.Group{{ID: "two", Lines: []string{"one"}}}
	if got := Members(n, "two"); len(got) != 1 || got[0].ID != "one" {
		t.Fatal("named group did not take precedence")
	}
	n.Groups[0].Lines = nil
	if len(Members(n, "two")) != 0 {
		t.Fatal("empty group unexpectedly gained a line")
	}
	n.Groups[0].Lines = []string{"one", "two"}
	if len(n.SelectableGroups()) != 1 {
		t.Fatal("multi-line group unexpectedly hidden")
	}
}

func TestSelectionWaves(t *testing.T) {
	for _, n := range []int{1, 3} {
		var count atomic.Int32
		schedule(t.Context(), 30, n, true, func(ctx context.Context, i int) bool {
			count.Add(1)
			if i == 0 {
				return true
			}
			<-ctx.Done()
			return false
		})
		if int(count.Load()) != n {
			t.Fatal(count.Load())
		}
	}
	var attempts atomic.Int32
	schedule(t.Context(), 30, 3, true, func(ctx context.Context, i int) bool { attempts.Add(1); return i == 29 })
	if attempts.Load() != 30 {
		t.Fatal("fallback skipped")
	}
	schedule(t.Context(), 30, 6, false, func(ctx context.Context, i int) bool { attempts.Add(1); return true })
	if attempts.Load() != 60 {
		t.Fatal("diagnostics incomplete")
	}
}
