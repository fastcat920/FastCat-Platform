package exit

import (
	"context"
	"testing"
	"time"
)

func TestDeviceBuckets(t *testing.T) {
	key := deviceRateKey{"panel", t.Name(), "phone"}
	a := acquireDeviceRate(key, 1)
	b := acquireDeviceRate(key, 1)
	other := acquireDeviceRate(deviceRateKey{"panel", t.Name(), "laptop"}, 1)
	defer a.release()
	defer b.release()
	defer other.release()
	if a != b || a == other {
		t.Fatal("incorrect isolation")
	}
	if !a.wait(t.Context(), 65535, true) || !a.wait(t.Context(), 65535, false) {
		t.Fatal("initial burst")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if b.wait(ctx, 65535, true) {
		t.Fatal("second connection bypassed budget")
	}
	done := make(chan bool, 1)
	go func() { done <- b.wait(t.Context(), 65535, false) }()
	time.Sleep(10 * time.Millisecond)
	a.set(0)
	select {
	case ok := <-done:
		if !ok {
			t.Fatal("rate change dropped data")
		}
	case <-time.After(250 * time.Millisecond):
		t.Fatal("stale wait")
	}
	if other.current.Load() == nil {
		t.Fatal("change affected other budget")
	}
}
