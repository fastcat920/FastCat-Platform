package control_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"slices"
	"sync"
	"testing"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/network/protocol"
	"github.com/quic-go/quic-go"
)

// TestEfficiencyPath measures application echoes over an authenticated QUIC
// session on loopback. Timing excludes setup and one warm-up per stream.
// Compare the same workload on the same host, never gate CI on wall time.
func TestEfficiencyPath(t *testing.T) {
	f := newFixture(t, 2*time.Minute)
	tcp, udp := echo(t)
	roots := f.node(t, tcp, udp)
	ctx := t.Context()
	user := f.device(t)
	_, err := user.Login(ctx, mail, pass, "efficiency")
	must(t, err)
	c, err := user.Connect(ctx, f.line, roots)
	must(t, err)
	defer c.CloseWithError(0, "done")
	const size = 1200
	var billed int64
	for _, path := range []struct{ network, target string }{{"tcp", tcp}, {"udp", udp}} {
		for _, load := range []struct{ streams, rounds int }{{1, 256}, {32, 32}} {
			name := fmt.Sprintf("%s/%d-streams", path.network, load.streams)
			if !t.Run(name, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
				defer cancel()
				deadline, _ := ctx.Deadline()
				streams := make([]*quic.Stream, load.streams)
				for i := range streams {
					s, e := protocol.Open(ctx, c, path.network, path.target)
					must(t, e)
					defer s.Close()
					defer s.CancelRead(0)
					must(t, s.SetDeadline(deadline))
					streams[i] = s
				}
				samples := make([]time.Duration, len(streams)*load.rounds)
				start := make(chan struct{})
				var ready, workers sync.WaitGroup
				ready.Add(len(streams))
				for i, s := range streams {
					workers.Go(func() {
						payload := bytes.Repeat([]byte{byte(i + 1)}, size)
						reply := make([]byte, size)
						exchange := func(seq int) error {
							binary.BigEndian.PutUint32(payload, uint32(seq))
							var n int
							var err error
							if path.network == "udp" {
								if err = protocol.WritePacket(s, payload); err != nil {
									return err
								}
								n, err = protocol.ReadPacket(s, reply)
							} else {
								if n, err = s.Write(payload); err != nil {
									return err
								}
								if n != len(payload) {
									return io.ErrShortWrite
								}
								n, err = io.ReadFull(s, reply)
							}
							if err != nil {
								return err
							}
							if n != size || !bytes.Equal(payload, reply) {
								return fmt.Errorf("echo mismatch (%d bytes)", n)
							}
							return nil
						}
						err := exchange(0)
						ready.Done()
						if err != nil {
							t.Errorf("warm-up stream %d: %v", i, err)
							return
						}
						<-start
						for j := range load.rounds {
							before := time.Now()
							if err := exchange(j + 1); err != nil {
								t.Errorf("stream %d round %d: %v", i, j, err)
								return
							}
							samples[i*load.rounds+j] = time.Since(before)
						}
					})
				}
				ready.Wait()
				before := time.Now()
				close(start)
				workers.Wait()
				elapsed := time.Since(before)
				if t.Failed() {
					return
				}
				slices.Sort(samples)
				p := func(q int) time.Duration { return samples[(q*len(samples)+99)/100-1] }
				t.Logf("verified %d echoes of %d B, RTT p50=%v p95=%v p99=%v, duplex payload %.2f MiB/s", len(samples), size, p(50), p(95), p(99), float64(2*size*len(samples))/(1<<20)/elapsed.Seconds())
			}) {
				return
			}
			billed += int64(load.streams * (load.rounds + 1) * size * 2)
		}
	}
	eventually(t, 8*time.Second, func() bool {
		var account api.Account
		must(t, user.Do(ctx, "GET", "/v1/account", nil, &account))
		return account.Used == billed
	})
	t.Logf("verified %d billed bytes including warm-up", billed)
}
