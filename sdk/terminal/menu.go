package terminal

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/client"
)

// The native page includes the same opaque session identifier used by status.
// A delayed request must not run with the credentials of a later login.
func memberScope(token string) string {
	if token == "" {
		return ""
	}
	scope := sha256.Sum256([]byte("fastcat-unread-v1/" + token))
	return hex.EncodeToString(scope[:16])
}

type menuRequest struct {
	ID, Scope, Op string
	Args          json.RawMessage
}

func (m *Engine) cancelMenus() {
	m.menuReads.Range(func(_, value any) bool {
		value.(context.CancelFunc)()
		return true
	})
}

func (m *Engine) menuClient(ctx context.Context, r menuRequest) (client.Client, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return client.Client{}, err
	}
	if m.options.Desk || m.c.Token == "" || memberScope(m.c.Token) != r.Scope {
		return client.Client{}, invalid
	}
	if m.feed != nil {
		if e := m.configure(ctx, r.Op); e != nil {
			return client.Client{}, e
		}
		if e := m.checkMemberAccess(ctx, r.Op); e != nil {
			return client.Client{}, e
		}
	}
	return m.c, nil
}

// A read owns its HTTP request, never the session, VPN, vault, or checkout.
// Copy the verified client under the lock, then release it for network I/O
// and guide formatting. Only this explicit set of member reads may do so.
func (m *Engine) readMenu(raw json.RawMessage) (any, error) {
	var r menuRequest
	if json.Unmarshal(raw, &r) != nil || r.ID == "" || len(r.ID) > 64 || r.Scope == "" {
		return nil, invalid
	}
	switch r.Op {
	case "devices", "traffic", "content", "orders", "order", "olderOrders", "paymentMethods", "history", "withdrawals", "giftHistory", "rewards", "invites", "noticePreferences", "noticeBot":
	default:
		return nil, invalid
	}
	if len(r.Args) == 0 {
		r.Args = json.RawMessage("{}")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, exists := m.menuReads.LoadOrStore(r.ID, cancel); exists {
		return nil, invalid
	}
	defer m.menuReads.Delete(r.ID)
	c, err := m.menuClient(ctx, r)
	if err != nil {
		return nil, err
	}
	// Use the regular endpoint and representation on a request-local client.
	reader := Engine{c: c}
	data, err := reader.run(ctx, r.Op, r.Args)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if errors.Is(err, api.Error{Code: "unauthorized"}) {
		m.mu.Lock()
		defer m.mu.Unlock()
		if ctx.Err() != nil || m.c.Token != c.Token || m.c.Base != c.Base {
			return nil, context.Canceled
		}
		m.clear()
	}
	return data, err
}
