package exit

import (
	"context"
	"testing"
	"time"
)

func TestSharedBudget(t *testing.T) {
	n := Node{BytesPerSecond: 10240}
	a, stop := n.pace("a")
	b, stop2 := n.pace("a")
	c, stop3 := n.pace("c")
	start := time.Now()
	done := make(chan bool, 2)
	go func() { done <- a(t.Context(), 1024) }()
	go func() { done <- b(t.Context(), 1024) }()
	if !c(t.Context(), 512) {
		t.Fatal("missing other account")
	}
	if !<-done || !<-done || time.Since(start) < 190*time.Millisecond {
		t.Fatal("each stream obtained the entire limit")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancel()
	if a(ctx, 65535) {
		t.Fatal("ignores cancellation")
	}
	stop()
	stop2()
	stop3()
	if len(n.rates) != 0 {
		t.Fatal("stale account entry")
	}
}
