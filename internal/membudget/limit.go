// Package membudget coordinates the terminal's Go soft limit with QUIC.
// This is process accounting, not RSS or a hard limit on native allocations.
package membudget

import (
	"os"
	"runtime/debug"
	"runtime/metrics"
	"sync"
)

var once sync.Once

func budget(platform string) int64 {
	switch platform {
	case "ios", "tvos":
		return 30 << 20
	case "android":
		return 96 << 20
	case "macos", "linux", "windows":
		return 256 << 20
	}
	return 0
}

// Start only in the client data plane. Never override operator tuning or
// raise an existing limit. Keep it through network changes and reconnects.
func Start(platform string) {
	limit := budget(platform)
	if limit == 0 {
		return
	}
	once.Do(func() {
		if _, ok := os.LookupEnv("GOMEMLIMIT"); !ok && debug.SetMemoryLimit(-1) > limit {
			debug.SetMemoryLimit(limit)
		}
	})
}

func pressure(total, released, limit, extra uint64) bool {
	if total < released || limit >= 1<<62 {
		return false
	}
	high := limit - limit/8
	return extra >= high || total-released >= high-extra
}

// Read only on window growth or pool shrink, never per packet.
func Pressure(extra uint64) bool {
	samples := [...]metrics.Sample{{Name: "/memory/classes/total:bytes"}, {Name: "/memory/classes/heap/released:bytes"}, {Name: "/gc/gomemlimit:bytes"}}
	metrics.Read(samples[:])
	return pressure(samples[0].Value.Uint64(), samples[1].Value.Uint64(), samples[2].Value.Uint64(), extra)
}
