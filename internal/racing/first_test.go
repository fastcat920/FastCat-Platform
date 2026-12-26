package racing

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

func TestRaceLosers(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	var started sync.WaitGroup
	started.Add(3)
	all := make(chan struct{})
	go func() { started.Wait(); close(all) }()
	var closed []string
	result, e := First(ctx, []string{"stuck", "late", "fast"}, 0, func(c context.Context, k string) (string, error) {
		started.Done()
		// The late arrival deliberately succeeds despite losing the race.
		// Only the parent test's deadline can abort this synchronization.
		select {
		case <-all:
		case <-ctx.Done():
			return "", ctx.Err()
		}
		if k != "fast" {
			<-c.Done()
		}
		if k == "stuck" {
			return "", c.Err()
		}
		return k, nil
	}, func(v string) { closed = append(closed, v) })
	if e != nil || result != "fast" || len(closed) != 1 || closed[0] != "late" {
		t.Fatal(result, e, closed)
	}
}
func TestRaceFailover(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	var seq []string
	var mu sync.Mutex
	out, e := First(ctx, []string{"a", "b", "c"}, time.Hour, func(_ context.Context, v string) (string, error) {
		mu.Lock()
		seq = append(seq, v)
		mu.Unlock()
		if v != "c" {
			return "", errors.New("not ready")
		}
		return v, nil
	}, func(string) { t.Error("winning connection closed") })
	if e != nil || out != "c" || len(seq) != 3 || seq[0] != "a" || seq[1] != "b" {
		t.Fatal(e, out, seq)
	}
	cancel()
	if _, e = First(ctx, []string{"a", "b"}, 0, func(context.Context, string) (string, error) { t.Error("cancelled dial started"); return "", nil }, func(string) {}); !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
}
