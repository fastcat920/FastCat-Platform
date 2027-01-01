package exit

import (
	"errors"
	"testing"
	"time"
)

func TestAvailabilityGuards(t *testing.T) {
	n := Node{MaxStale: time.Minute}
	if n.Available() {
		t.Fatal("uninitialized node")
	}
	n.updated = time.Now()
	if !n.Available() {
		t.Fatal("fresh node")
	}
	n.updated = time.Now().Add(-2 * time.Minute)
	if n.Available() {
		t.Fatal("stale node")
	}
	n.updated = time.Now()
	n.failed = errors.New("ledger failed")
	if n.Available() {
		t.Fatal("unhealthy node")
	}
}
