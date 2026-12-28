package protocol

import (
	"sync/atomic"
	"testing"
	"time"
)

// A transport read loop may be inside the release callback when the caller
// cancels both halves in a defer. Cleanup must wait for that callback.
func TestProbeCleanupWaitsForRelease(t *testing.T) {
	entered, proceed, returned := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var count atomic.Int32
	stream := Track(nil, t.Context(), "test", func() { count.Add(1); close(entered); <-proceed })
	stream.mark(writeDone)
	go stream.mark(readDone)
	<-entered
	started := make(chan struct{})
	go func() { close(started); stream.mark(writeDone); stream.mark(readDone); close(returned) }()
	<-started
	select {
	case <-returned:
		close(proceed)
		t.Fatal("cleanup returned before release completed")
	case <-time.After(30 * time.Millisecond):
	}
	close(proceed)
	select {
	case <-returned:
	case <-time.After(time.Second):
		t.Fatal("release stalled")
	}
	if count.Load() != 1 {
		t.Fatal("double release")
	}
}
