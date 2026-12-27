package terminal

import (
	"bufio"
	"context"
	"net/http"
	"time"
)

// Stream reads run outside the engine lock so sending a message never waits for an event.
type chatFeed struct {
	cancel context.CancelFunc
	sync   chan struct{}
	done   chan struct{}
}

func (m *Engine) stopChatFeed() {
	if m.chatFeed != nil {
		m.chatFeed.cancel()
		m.chatFeed = nil
	}
}
func (m *Engine) chatWait() string {
	m.mu.Lock()
	if m.chatFeed == nil {
		if m.c.Token == "" || m.c.HTTP == nil {
			m.mu.Unlock()
			return "false"
		}
		path := "/v1/support/events"
		if m.options.Desk {
			path = "/v1/admin/support/events"
		}
		ctx, cancel := context.WithTimeout(context.Background(), 85*time.Second)
		req, e := m.c.Request(ctx, "GET", path, nil)
		if e != nil {
			cancel()
			m.mu.Unlock()
			return "false"
		}
		req.Header.Set("Accept", "text/event-stream")
		c := *m.c.HTTP
		c.Timeout = 85 * time.Second
		c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		f := &chatFeed{cancel, make(chan struct{}, 1), make(chan struct{})}
		m.chatFeed = f
		go func() {
			defer close(f.done)
			defer cancel()
			resp, err := c.Do(req)
			if err != nil {
				return
			}
			defer resp.Body.Close()
			if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "text/event-stream" {
				return
			}
			scan := bufio.NewScanner(resp.Body)
			for scan.Scan() {
				if scan.Text() == "data: sync" {
					select {
					case f.sync <- struct{}{}:
					default:
					}
				}
			}
		}()
	}
	f := m.chatFeed
	m.mu.Unlock()
	select {
	case <-f.sync:
		return "true"
	case <-time.After(25 * time.Second):
		return "true"
	case <-f.done:
		m.mu.Lock()
		if m.chatFeed == f {
			m.chatFeed = nil
		}
		m.mu.Unlock()
		return "false"
	}
}
