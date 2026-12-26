package terminal

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"fastcat.local/platform/internal/experience"
	"fastcat.local/platform/network/protocol"
	"fastcat.local/platform/sdk/client"
)

func TestPoolCapacityAndDrain(t *testing.T) {
	dsn := os.Getenv("FCP_TEST_DB")
	if dsn == "" {
		t.Skip("isolated database required")
	}
	ctx := t.Context()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	must(experience.Run(ctx, "127.0.0.1", dsn, true, func(scene experience.Scene) error {
		cfg := scene.Config
		key, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		must(e)
		conf, e := json.Marshal(config{Name: "capacity", Base: cfg.Base, Root: cfg.DER, TestTarget: cfg.Target})
		must(e)
		engine, e := New(string(conf), liveIdentity{key}, "")
		must(e)
		defer engine.Close()
		data, _ := json.Marshal(map[string]string{"email": cfg.Email, "password": cfg.Password})
		engine.Invoke("login", string(data))
		engine.Invoke("connect", `{"mode":"probe"}`)
		conn := engine.active
		if conn == nil {
			t.Fatal("no authenticated connection")
		}
		// A valid short grant must not be discarded just because a
		// configured dial timeout is longer than its lifetime.
		conn.Timeout = 10 * time.Minute
		conn.IdleTimeout = 150 * time.Millisecond
		if s := conn.Stats(); s.Connections != 1 || s.Active != 0 || s.Expansions != 0 {
			t.Fatal(s)
		}
		var wg sync.WaitGroup
		const dataCap = 254
		held := make([]*protocol.TrackedStream, dataCap)
		gate := make(chan struct{}, 16)
		for i := range held {
			wg.Go(func() {
				gate <- struct{}{}
				defer func() { <-gate }()
				s, e := conn.Open(ctx, "tcp", cfg.Target)
				if e != nil {
					t.Error(i, e)
					return
				}
				held[i] = s
			})
		}
		wg.Wait()
		if t.Failed() {
			return nil
		}
		for i := 0; i < 2; i++ {
			s, e := conn.OpenProbe(ctx, "tcp", cfg.Target)
			must(e)
			held = append(held, s)
		}
		if s := conn.Stats(); s.Connections != 4 || s.Expansions != 3 || s.Peak != 256 || s.Probes != 2 {
			t.Fatal(s)
		}
		short, cancel := context.WithTimeout(ctx, 10*time.Millisecond)
		defer cancel()
		_, e = conn.OpenProbe(short, "tcp", cfg.Target)
		if !errors.Is(e, context.DeadlineExceeded) {
			t.Fatal("caller deadline", e)
		}
		must(held[0].Close())
		if conn.Stats().Active != 256 {
			t.Fatal("half-close returned credit")
		}
		start := time.Now()
		_, e = conn.Open(ctx, "tcp", cfg.Target)
		if !errors.Is(e, client.ErrCapacity) || time.Since(start) < 450*time.Millisecond || time.Since(start) > 2*time.Second {
			t.Fatal("capacity deadline", e, time.Since(start))
		}
		finish := func(s *protocol.TrackedStream) { s.CancelRead(0); _ = s.Close(); s.CancelWrite(0) }
		wg.Go(func() { time.Sleep(40 * time.Millisecond); finish(held[0]) })
		s, e := conn.Open(ctx, "tcp", cfg.Target)
		must(e)
		wg.Wait()
		held[0] = s
		for _, s := range held {
			wg.Go(func() { finish(s) })
		}
		wg.Wait()
		deadline := time.Now().Add(3 * time.Second)
		for conn.Stats().Connections > 1 && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
		if s := conn.Stats(); s.Connections != 1 || s.Active != 0 || s.Acquired != s.Released || s.Timeouts != 1 || s.Shrinks != 3 {
			t.Fatal(s)
		} else {
			t.Logf("capacity %+v", s)
		}
		// A rejected destination must not burn a stream credit or trigger failover.
		if _, e = conn.Open(ctx, "tcp", "denied.invalid:443"); e == nil || conn.Stats().Active != 0 {
			t.Fatal(e, conn.Stats())
		}
		a, e := conn.Open(ctx, "tcp", cfg.Target)
		must(e)
		conn.Close()
		deadline = time.Now().Add(time.Second)
		for conn.Stats().Active > 0 && time.Now().Before(deadline) {
			time.Sleep(time.Millisecond)
		}
		if conn.Stats().Active != 0 {
			t.Fatal("leaked stream on connection close")
		}
		finish(a)
		if conn.Stats().Active != 0 {
			t.Fatal("duplicate release")
		}
		return nil
	}))
}
