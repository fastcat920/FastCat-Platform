package packet

import (
	"sync"
	"time"
)

// The callback and a packet arriving at the idle boundary must agree on
// whether the flow is still live. Never let a late callback revive a closed flow.
type flowIdle struct {
	mu     sync.Mutex
	window time.Duration
	last   time.Time
	timer  *time.Timer
	closed bool
	expire func()
}

func newFlowIdle(window time.Duration, expire func()) *flowIdle {
	f := &flowIdle{window: window, last: time.Now(), expire: expire}
	f.mu.Lock()
	f.timer = time.AfterFunc(window, f.check)
	f.mu.Unlock()
	return f
}

func (f *flowIdle) touch() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return false
	}
	f.last = time.Now()
	return true
}

func (f *flowIdle) check() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return
	}
	if remaining := f.window - time.Since(f.last); remaining > 0 {
		f.timer.Reset(remaining)
		return
	}
	f.closed = true
	f.expire()
}

func (f *flowIdle) stop() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
	f.timer.Stop()
}
