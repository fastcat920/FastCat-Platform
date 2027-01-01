package exit

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/time/rate"
)

// All listeners for one control plane share device buckets in this process.
// The authenticated agent snapshot supplies current rates, including changes
// made after a connection was established. Never trust a client-supplied rate.
type deviceRateKey struct{ panel, account, device string }

var deviceRates = struct {
	sync.Mutex
	active map[deviceRateKey]*deviceRate
}{active: make(map[deviceRateKey]*deviceRate)}

type deviceRate struct {
	key        deviceRateKey
	refs       int
	generation uint64
	current    atomic.Pointer[duplex]
}
type duplex struct {
	mbps     int
	up, down *rate.Limiter
	changed  chan struct{}
}

func acquireDeviceRate(k deviceRateKey, mbps int) *deviceRate {
	deviceRates.Lock()
	defer deviceRates.Unlock()
	d := deviceRates.active[k]
	if d == nil {
		d = &deviceRate{key: k}
		deviceRates.active[k] = d
	}
	d.refs++
	d.set(mbps)
	return d
}
func (d *deviceRate) release() {
	deviceRates.Lock()
	defer deviceRates.Unlock()
	d.refs--
	if d.refs != 0 {
		return
	}
	// Keep credit across fast reconnects for longer than a full refill.
	d.generation++
	gen := d.generation
	time.AfterFunc(time.Second, func() {
		deviceRates.Lock()
		defer deviceRates.Unlock()
		if d.refs == 0 && d.generation == gen {
			delete(deviceRates.active, d.key)
		}
	})
}
func (d *deviceRate) set(mbps int) {
	for {
		old := d.current.Load()
		if (old == nil && mbps == 0) || (old != nil && old.mbps == mbps) {
			return
		}
		var next *duplex
		if mbps > 0 {
			speed := rate.Limit(mbps) * 125000
			// At least one full datagram, normally 20ms of traffic.
			burst := max(65536, int(speed/50))
			next = &duplex{mbps, rate.NewLimiter(speed, burst), rate.NewLimiter(speed, burst), make(chan struct{})}
		}
		if d.current.CompareAndSwap(old, next) {
			if old != nil {
				close(old.changed)
			}
			return
		}
	}
}

func (d *deviceRate) wait(ctx context.Context, size int, upload bool) bool {
	for {
		limits := d.current.Load()
		if limits == nil {
			return true
		}
		bucket := limits.down
		if upload {
			bucket = limits.up
		}
		now := time.Now()
		r := bucket.ReserveN(now, size)
		if !r.OK() {
			return false
		}
		delay := r.DelayFrom(now)
		if delay <= 0 {
			return ctx.Err() == nil
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			r.Cancel()
			return false
		case <-limits.changed:
			timer.Stop()
			continue
		case <-timer.C:
			return ctx.Err() == nil
		}
	}
}
