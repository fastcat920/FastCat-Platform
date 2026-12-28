package terminal

import (
	"context"
	"golang.org/x/sync/singleflight"
	"sync/atomic"
	"testing"
	"testing/synctest"
)

func TestSharedLookup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var g singleflight.Group
		var calls atomic.Int32
		gate := make(chan struct{})
		lookup := func() (string, error) { calls.Add(1); <-gate; return "ok", nil }
		done := make(chan string, 16)
		for range 16 {
			go func() { v, _ := sharedLookup(t.Context(), &g, "test.invalid", lookup); done <- v }()
		}
		synctest.Wait()
		close(gate)
		for range 16 {
			if <-done != "ok" {
				t.Fatal("result")
			}
		}
		if calls.Load() != 1 {
			t.Fatal(calls.Load())
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := sharedLookup(ctx, &g, "test.invalid", lookup); err != context.Canceled {
			t.Fatal(err)
		}
	})
}
