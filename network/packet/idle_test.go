package packet

import (
	"fastcat.local/platform/network/protocol"
	"net"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestFlowIdle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int32
		f := newFlowIdle(time.Minute, func() { calls.Add(1) })
		for range 5 {
			time.Sleep(59 * time.Second)
			if !f.touch() {
				t.Fatal("active flow expired")
			}
		}
		time.Sleep(time.Minute - time.Nanosecond)
		synctest.Wait()
		if calls.Load() != 0 {
			t.Fatal("premature timeout")
		}
		time.Sleep(time.Nanosecond)
		synctest.Wait()
		if calls.Load() != 1 || f.touch() {
			t.Fatal("expired flow still live")
		}
		f.stop()
		stopped := newFlowIdle(time.Minute, func() { t.Error("callback after stop") })
		stopped.stop()
		time.Sleep(2 * time.Minute)
	})
}
func TestDatagramTimeout(t *testing.T) {
	for _, mode := range []string{"uplink", "downlink", "blocked-write", "closed"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				local, c := net.Pipe()
				r, remote := net.Pipe()
				defer local.Close()
				defer remote.Close()
				done := make(chan struct{})
				go func() { defer close(done); datagrams(c, mockPipe{r}) }()
				synctest.Wait()
				buf := make([]byte, 1200)
				for range 3 {
					time.Sleep(59 * time.Second)
					switch mode {
					case "uplink":
						go func() { local.Write(buf) }()
						if _, err := protocol.ReadPacket(remote, make([]byte, len(buf))); err != nil {
							t.Fatal(err)
						}
					case "downlink":
						go func() { protocol.WritePacket(remote, buf) }()
						if _, err := local.Read(make([]byte, len(buf))); err != nil {
							t.Fatal(err)
						}
					case "blocked-write", "closed":
						if _, err := local.Write(buf); err != nil {
							t.Fatal(err)
						}
					}
					if mode == "closed" || mode == "blocked-write" {
						break
					}
				}
				if mode == "closed" {
					remote.Close()
				} else {
					time.Sleep(59 * time.Second)
					select {
					case <-done:
						t.Fatal("premature shutdown")
					default:
					}
					time.Sleep(time.Second)
				}
				synctest.Wait()
				select {
				case <-done:
				default:
					t.Fatal("timeout did not unblock")
				}
			})
		})
	}
}
