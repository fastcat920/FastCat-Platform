package control

import (
	"context"
	"testing"
	"time"
)

func TestNoticeWorkerWake(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	wake := make(chan struct{}, 1)
	calls := make(chan struct{}, 2)
	done := make(chan struct{})
	go func() {
		defer close(done)
		noticeWorker(ctx, "test", wake, func(context.Context, int64) (bool, error) { calls <- struct{}{}; return false, nil })
	}()
	<-calls
	wakeQueue(wake)
	select {
	case <-calls:
	case <-time.After(time.Second):
		t.Fatal("worker waited for recovery ticker")
	}
	cancel()
	<-done
	wakeQueue(wake)
	wakeQueue(wake)
	if len(wake) != 1 {
		t.Fatal("wake requests must coalesce")
	}
}
