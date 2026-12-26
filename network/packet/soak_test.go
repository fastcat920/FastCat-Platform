package packet

import (
	"bytes"
	"encoding/binary"
	"io"
	"os"
	"runtime"
	"testing"
	"time"
)

// Opt-in local stack soak. Reuse the same two flows throughout; a reconnect
// would hide idle or lifetime regressions. No external target, real TUN or DB.
func TestStackSoak(t *testing.T) {
	arg := os.Getenv("FCP_STACK_SOAK")
	if arg == "" {
		t.Skip("set FCP_STACK_SOAK to a duration")
	}
	duration, err := time.ParseDuration(arg)
	if err != nil || duration <= 0 || duration > 24*time.Hour {
		t.Fatal("invalid FCP_STACK_SOAK")
	}
	tcp, udp := echoConn(t, "tcp"), echoConn(t, "udp")
	start := time.Now()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	src, dst := make([]byte, 1200), make([]byte, 1201)
	var rounds uint64
	var worst time.Duration
	for {
		at := time.Now()
		binary.BigEndian.PutUint64(src, rounds)
		deadline := at.Add(10 * time.Second)
		if err := tcp.SetDeadline(deadline); err != nil {
			t.Fatal(err)
		}
		if err := udp.SetDeadline(deadline); err != nil {
			t.Fatal(err)
		}
		if n, err := tcp.Write(src); err != nil || n != len(src) {
			t.Fatal("tcp write", n, err)
		}
		if _, err := io.ReadFull(tcp, dst[:len(src)]); err != nil || !bytes.Equal(src, dst[:len(src)]) {
			t.Fatal("tcp echo", rounds, err)
		}
		if n, err := udp.Write(src); err != nil || n != len(src) {
			t.Fatal("udp write", n, err)
		}
		if n, err := udp.Read(dst); err != nil || !bytes.Equal(src, dst[:n]) {
			t.Fatal("udp echo", rounds, n, err)
		}
		rounds++
		worst = max(worst, time.Since(at))
		elapsed := time.Since(start)
		if rounds == 1 || rounds%300 == 0 || elapsed >= duration {
			var m runtime.MemStats
			runtime.ReadMemStats(&m)
			t.Logf("elapsed=%v rounds=%d heap_bytes=%d goroutines=%d worst_pair=%v", elapsed, rounds, m.HeapAlloc, runtime.NumGoroutine(), worst)
		}
		if elapsed >= duration {
			return
		}
		<-tick.C
	}
}
