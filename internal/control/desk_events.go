package control

import (
	"context"
	"fmt"
	"github.com/jackc/pgx/v5"
	"net/http"
	"sync"
	"time"
)

// One LISTEN connection per active API process, independent of the query pool.
// Events invalidate views only. Data always goes through the authorized read APIs.
type deskEvents struct {
	mu      sync.Mutex
	clients map[string]map[chan struct{}]bool
	cancel  context.CancelFunc
}

func (h *deskEvents) signal(keys ...string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, k := range keys {
		for ch := range h.clients[k] {
			select {
			case ch <- struct{}{}:
			default:
			}
		}
	}
}
func (s *Server) subscribeDesk(key string) (chan struct{}, func()) {
	h := &s.events
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.clients) == 0 {
		h.clients = make(map[string]map[chan struct{}]bool)
		ctx, cancel := context.WithCancel(context.Background())
		h.cancel = cancel
		go s.listenDesk(ctx)
	}
	ch := make(chan struct{}, 1)
	if h.clients[key] == nil {
		h.clients[key] = map[chan struct{}]bool{}
	}
	h.clients[key][ch] = true
	return ch, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		delete(h.clients[key], ch)
		if len(h.clients[key]) == 0 {
			delete(h.clients, key)
		}
		if len(h.clients) == 0 {
			h.cancel()
		}
	}
}
func (s *Server) listenDesk(ctx context.Context) {
	for ctx.Err() == nil {
		c, e := pgx.ConnectConfig(ctx, s.DB.Config().ConnConfig.Copy())
		if e == nil {
			_, e = c.Exec(ctx, "LISTEN fcp_chat")
			if e == nil {
				h := &s.events
				h.mu.Lock()
				for _, clients := range h.clients {
					for ch := range clients {
						select {
						case ch <- struct{}{}:
						default:
						}
					}
				}
				h.mu.Unlock()
				for {
					n, err := c.WaitForNotification(ctx)
					if err != nil {
						break
					}
					h.signal("staff", n.Payload)
				}
			}
			c.Close(ctx)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
	}
}
func (s *Server) deskStream(q *request) (any, error) {
	key := "staff"
	if q.staff.ID == "" {
		if q.account != "" {
			key = "a:" + q.account
		} else if q.visitor != "" {
			key = "g:" + q.visitor
		} else {
			return nil, unauthorized
		}
	}
	events, stop := s.subscribeDesk(key)
	defer stop()
	ctrl := http.NewResponseController(q.w)
	q.w.Header().Set("Content-Type", "text/event-stream")
	q.w.Header().Set("X-Accel-Buffering", "no")
	write := func(frame string) bool {
		_ = ctrl.SetWriteDeadline(time.Now().Add(15 * time.Second))
		_, err := fmt.Fprint(q.w, frame+"\n\n")
		return err == nil && ctrl.Flush() == nil
	}
	if !write("data: sync") {
		return nil, nil
	}
	heartbeat := time.NewTicker(10 * time.Second)
	defer heartbeat.Stop()
	expiry := time.NewTimer(75 * time.Second)
	defer expiry.Stop()
	for {
		select {
		case <-q.Done():
			return nil, nil
		case <-expiry.C:
			return nil, nil
		case <-heartbeat.C:
			if !write(": ping") {
				return nil, nil
			}
		case <-events:
			if !write("data: sync") {
				return nil, nil
			}
		}
	}
}
