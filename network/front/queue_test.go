package front

import (
	"sync"
	"testing"
)

func TestSharedBudget(t *testing.T) {
	if !reserveQueued(processQueueLimit - 1536) {
		t.Fatal("initial")
	}
	defer processQueued.Add(-(processQueueLimit - 1536))
	var wg sync.WaitGroup
	var f Forwarder
	for range 32 {
		wg.Go(func() {
			if reserveQueued(1536) {
				f.queued.Add(1536)
			}
		})
	}
	wg.Wait()
	if f.queued.Load() != 1536 || processQueued.Load() != processQueueLimit {
		t.Fatal("overcommit")
	}
	f.recycle(make([]byte, 17, 1536))
	if f.queued.Load() != 0 || processQueued.Load() != processQueueLimit-1536 {
		t.Fatal("lost credit")
	}
}
