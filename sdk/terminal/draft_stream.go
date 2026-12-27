package terminal

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"time"
)

type draftRun struct {
	cancel context.CancelFunc
	events chan json.RawMessage
}

func (m *Engine) stopDraft() {
	if m.draftStream != nil {
		m.draftStream.cancel()
		m.draftStream = nil
	}
}
func (m *Engine) draftEvent(op string, b json.RawMessage) (any, error) {
	if op == "draftCancel" {
		m.stopDraft()
		return true, nil
	}
	if m.c.Token == "" || m.c.HTTP == nil {
		return nil, invalid
	}
	if op == "draftNext" {
		if m.draftStream == nil {
			return nil, invalid
		}
		select {
		case event, ok := <-m.draftStream.events:
			if !ok {
				m.stopDraft()
				return nil, invalid
			}
			return event, nil
		default:
			return map[string]bool{"waiting": true}, nil
		}
	}
	m.stopDraft()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	req, e := m.c.Request(ctx, "POST", "/v1/admin/support/ai/draft", b)
	if e != nil {
		cancel()
		return nil, e
	}
	req.Header.Set("Accept", "application/x-ndjson")
	c := *m.c.HTTP
	c.Timeout = 20 * time.Second
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	run := &draftRun{cancel, make(chan json.RawMessage, 64)}
	m.draftStream = run
	go func() {
		defer close(run.events)
		defer cancel()
		resp, err := c.Do(req)
		if err != nil {
			return
		}
		defer resp.Body.Close()
		dec := json.NewDecoder(io.LimitReader(resp.Body, 1<<20))
		for {
			var event json.RawMessage
			if dec.Decode(&event) != nil {
				return
			}
			if resp.StatusCode != 200 {
				var fault struct{ Code string }
				if json.Unmarshal(event, &fault) != nil {
					return
				}
				event, _ = json.Marshal(map[string]string{"error": fault.Code})
			}
			select {
			case run.events <- event:
			case <-ctx.Done():
				return
			}
		}
	}()
	return true, nil
}
