package terminal

import (
	"context"
	"encoding/json"
	"time"
)

// Called only by the account UI. The VPN extension, push handler and support
// app must not renew the member's foreground lease. Do not hold the engine
// lock for network I/O or mutate a session on a late response.
func (m *Engine) devicePresence(raw json.RawMessage) (bool, error) {
	var signal struct {
		Foreground *bool  `json:"foreground"`
		Scope      string `json:"scope"`
		At         int64  `json:"at_ms"`
	}
	if json.Unmarshal(raw, &signal) != nil || signal.Foreground == nil || signal.Scope == "" {
		return false, invalid
	}
	m.mu.Lock()
	c := m.c
	now := time.Now()
	approved := !m.options.Desk && c.Token != "" && signal.Scope == memberScope(c.Token) &&
		(m.feed == nil || m.feed.Last.Fresh(now))
	m.mu.Unlock()
	if !approved || signal.At < now.UnixMilli()-60000 || signal.At > now.UnixMilli()+60000 {
		return false, invalid
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	err := c.Do(ctx, "POST", "/v1/devices/presence", map[string]any{
		"foreground": *signal.Foreground, "at_ms": signal.At,
	}, nil)
	return err == nil, err
}
