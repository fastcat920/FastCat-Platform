package desktopvpn

import (
	"context"
	"net"
	"sync"
	"testing"
	"time"

	"fastcat.local/platform/network/packet"
)

func TestDeviceFailureAndConcurrentShutdown(t *testing.T) {
	for _, failed := range []bool{true, false} {
		stack, err := packet.New(func(context.Context, string, string) (packet.Pipe, error) { return nil, ErrUnavailable })
		if err != nil {
			t.Fatal(err)
		}
		a, b := net.Pipe()
		s := pump(a, stack)
		if _, err = b.Write([]byte{1, 2, 3}); err != nil {
			t.Fatal(err)
		}
		until := time.Now().Add(time.Second)
		for s.Stats().Dropped != 1 && time.Now().Before(until) {
			time.Sleep(time.Millisecond)
		}
		if s.Stats().Dropped != 1 {
			t.Fatal("invalid packet not counted")
		}
		if failed {
			b.Close()
			for s.Live() && time.Now().Before(until) {
				time.Sleep(time.Millisecond)
			}
			if s.Live() {
				t.Fatal("adapter failure was not detected")
			}
		}
		var wg sync.WaitGroup
		for range 6 {
			wg.Go(s.Close)
		}
		done := make(chan struct{})
		go func() { wg.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatal("blocked pump during disconnect")
		}
		b.Close()
		if s.Live() || stack.Read() != nil {
			t.Fatal("stack still active")
		}
	}
}
