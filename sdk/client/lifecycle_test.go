package client

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestRefreshInterruption(t *testing.T) {
	for _, op := range []string{"close", "switch"} {
		t.Run(op, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			started := make(chan struct{}, 1)
			old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				select {
				case started <- struct{}{}:
				default:
				}
				select {
				case <-r.Context().Done():
				case <-ctx.Done():
				}
			}))
			defer old.Close()
			current := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(`{"lines":[]}`))
			}))
			defer current.Close()
			c := &Connection{API: Client{Base: old.URL}}
			defer c.Close()
			done := make(chan error, 1)
			go func() { _, e := c.Connect(ctx); done <- e }()
			select {
			case <-started:
			case <-ctx.Done():
				t.Fatal("request did not start")
			}
			short, stop := context.WithTimeout(ctx, 15*time.Millisecond)
			_, e := c.Open(short, "tcp", "unused.invalid:443")
			stop()
			if !errors.Is(e, context.DeadlineExceeded) {
				t.Fatal("waiting caller blocked or misclassified", e)
			}
			want := errClosed
			if op == "switch" {
				c.ApplyEndpoint(current.URL, time.Now().Add(time.Hour))
				want = ErrUnavailable
			} else {
				c.Close()
			}
			select {
			case e := <-done:
				if !errors.Is(e, want) {
					t.Fatalf("got %v, want %v", e, want)
				}
			case <-ctx.Done():
				t.Fatal("stale authorization lookup was not cancelled")
			}
		})
	}
}
