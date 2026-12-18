package staging

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"fastcat.local/platform/sdk/remote"
)

type Progress struct {
	State    string `json:"state"`
	Received int64  `json:"received"`
	Total    int64  `json:"total"`
	Build    int64  `json:"build"`
	Reason   string `json:"reason,omitempty"`
	Status   int    `json:"http,omitempty"`
	Path     string `json:"path,omitempty"`
}

// Each transfer owns its own context and files, never the VPN or API mutex.
type Transfer struct {
	target remote.Update
	cancel context.CancelFunc
	done   chan struct{}
	mu     sync.Mutex
	p      Progress
}

func Start(dir string, u remote.Update, transport http.RoundTripper) *Transfer {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	t := &Transfer{target: u, cancel: cancel, done: make(chan struct{}), p: Progress{State: "downloading", Build: u.Build, Total: u.Artifact.Size}}
	go func() {
		defer close(t.done)
		defer cancel()
		_, e := Fetch(ctx, dir, u, transport, func(n int64) { t.mu.Lock(); t.p.Received = n; t.mu.Unlock() })
		t.mu.Lock()
		defer t.mu.Unlock()
		var fail Failure
		switch {
		case errors.Is(ctx.Err(), context.Canceled):
			t.p.State = "cancelled"
		case ctx.Err() != nil:
			t.p.State = "failed"
			t.p.Reason = "timeout"
		case e == nil:
			t.p.State = "ready"
		case errors.As(e, &fail):
			t.p.State = "failed"
			t.p.Reason = fail.Reason
			t.p.Status = fail.Status
		default:
			t.p.State = "failed"
			t.p.Reason = "storage"
		}
	}()
	return t
}
func (t *Transfer) Snapshot() Progress {
	if t == nil {
		return Progress{State: "idle"}
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.p
}
func (t *Transfer) Matches(v *remote.Update) bool {
	return t != nil && v != nil && t.target.Build == v.Build && t.target.Version == v.Version && t.target.Artifact == v.Artifact
}
func (t *Transfer) Stop() {
	if t != nil {
		t.cancel()
		<-t.done
	}
}
