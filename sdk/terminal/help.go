package terminal

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/network/protocol"
	"fastcat.local/platform/sdk/client"
)

func publicNetwork(n api.Network) map[string]any {
	view := n.PublicView()
	view["protocol"] = strings.ToUpper(protocol.ALPN)
	d := client.RouteDirectory(n)
	view["sections"] = d.Sections
	view["manual_only"] = d.ManualOnly
	return view
}

func (m *Engine) callJSON(ctx context.Context, method, path string, in any) (any, error) {
	var out json.RawMessage
	e := m.c.Do(ctx, method, "/v1/"+path, in, &out)
	return out, e
}
func (m *Engine) help(ctx context.Context, op string, b json.RawMessage, ident string) (any, error) {
	if op == "content" {
		return m.callJSON(ctx, "GET", "public/content", nil)
	}
	if m.c.Token == "" {
		return nil, api.Error{Code: "unauthorized"}
	}
	switch op {
	case "supportOpen":
		return m.callJSON(ctx, "POST", "support/open", nil)
	case "supportStatus":
		return m.callJSON(ctx, "GET", "support/status", nil)
	case "supportRating":
		return m.callJSON(ctx, "POST", "support/rating", b)
	case "supportSelfCheck":
		return m.callJSON(ctx, "POST", "support/self-check", b)
	case "supportConsent":
		return m.callJSON(ctx, "POST", "support/consent", b)
	case "supportAssist":
		// Only a pending one-shot refresh assigned to this session can take effect.
		// Recheck at completion. Only the authenticated network response can
		// retire an endpoint. A support operator cannot choose a destination.
		if !id.MatchString(ident) {
			return nil, invalid
		}
		var thread api.Thread
		if e := m.c.Do(ctx, "GET", "/v1/support/status", nil, &thread); e != nil {
			return nil, e
		}
		if thread.RefreshID != ident {
			return nil, api.Error{Code: "forbidden"}
		}
		n, e := m.c.Network(ctx)
		if e != nil {
			return nil, e
		}
		if e = m.c.Do(ctx, "POST", "/v1/support/refreshed", api.Code{Code: ident}, nil); e != nil {
			return nil, e
		}
		m.rememberNetwork(n, true)
		return publicNetwork(n), nil
	}
	return m.chat(ctx, "support/", op, b, ident)
}
func (m *Engine) chat(ctx context.Context, base, op string, b json.RawMessage, ident string) (any, error) {
	switch op {
	case "supportMessages":
		return m.callJSON(ctx, "POST", base+"messages", b)
	case "supportSend":
		return m.callJSON(ctx, "POST", base+"send", b)
	case "supportPresence":
		// Visibility is best effort. Don't queue a full network timeout
		// ahead of an outgoing chat message.
		ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		return m.callJSON(ctx, "POST", base+"presence", b)
	case "supportRead":
		return m.callJSON(ctx, "POST", base+"read", b)
	case "supportImage":
		if id.MatchString(ident) {
			return m.callJSON(ctx, "GET", base+"files/"+ident, nil)
		}
	}
	return nil, invalid
}

// The seat cannot invoke commerce, account, proxy or network operations.
// Staff calls never use member endpoints, even when the employee is also
// a paying member. A signed-in seat can only modify its own profile.
var deskRoutes = map[string]string{
	"claim":             "POST admin/support/{id}/claim",
	"release":           "POST admin/support/{id}/release",
	"close":             "POST admin/support/{id}/close",
	"deskCase":          "POST admin/support/{id}/case",
	"deskQueue":         "POST admin/support/queue",
	"deskPreview":       "POST admin/support/{id}/preview",
	"deskContext":       "POST admin/support/{id}/context",
	"deskHistory":       "POST admin/support/{id}/history",
	"deskSummary":       "POST admin/support/{id}/summary",
	"deskHandback":      "POST admin/support/{id}/handback",
	"deskTargets":       "GET admin/support/targets",
	"deskTransfer":      "POST admin/support/{id}/transfer",
	"aiOptions":         "GET admin/support/ai/options",
	"aiDraft":           "POST admin/support/ai/draft",
	"aiKnowledge":       "GET admin/support/ai/knowledge",
	"aiDocument":        "GET admin/support/ai/documents/{id}",
	"aiRetrieve":        "POST admin/support/ai/retrieve",
	"snippets":          "POST admin/support/snippets",
	"saveDeskReply":     "POST admin/support/replies",
	"addDeskCategory":   "POST admin/support/reply-categories",
	"replyCategories":   "GET admin/support/reply-categories",
	"noticeFeed":        "GET admin/inbox",
	"noticePage":        "POST admin/inbox/list",
	"noticeReceipt":     "POST admin/inbox/receipt",
	"noticePreferences": "GET admin/inbox/preferences",
	"noticeSave":        "POST admin/inbox/preferences",
	"noticeBot":         "GET admin/inbox/telegram",
	"noticeLink":        "POST admin/inbox/telegram/link",
	"noticeUnlink":      "POST admin/inbox/telegram/unlink",
	"noticeRegister":    "POST admin/support/push/register",
	"noticeUnregister":  "POST admin/support/push/unregister",
	"noticeStatus":      "GET admin/support/push/status",
	"deskHeartbeat":     "POST admin/support/heartbeat",
	"duty":              "GET admin/support/duty",
	"saveDuty":          "POST admin/support/duty",
}

func (m *Engine) desk(ctx context.Context, op string, b json.RawMessage, ident, email, password string) (any, error) {
	if op == "login" {
		if m.c.Token != "" {
			return nil, invalid
		}
		pub, e := m.c.Key.PublicKey()
		if e != nil {
			return nil, e
		}
		var auth api.StaffAuth
		if e = m.c.Do(ctx, "POST", "/v1/staff/login", api.Login{Name: m.options.Name, Email: email, Password: password, Public: pub}, &auth); e != nil {
			return nil, e
		}
		if !auth.Staff.HasRole("support") {
			c := m.c
			c.Token = auth.Token
			_ = c.Do(ctx, "POST", "/v1/admin/logout", nil, nil)
			return nil, api.Error{Code: "forbidden"}
		}
		m.c.Token = auth.Token
		m.sess.Session = api.Session{Token: auth.Token, Expires: auth.Expires}
		return m.status(), nil
	}
	if m.c.Token == "" {
		return nil, api.Error{Code: "unauthorized"}
	}
	if path, ok := deskRoutes[op]; ok {
		method, route, _ := strings.Cut(path, " ")
		var input any = b
		if strings.Contains(route, "{id}") {
			// Only a server-issued identifier may fill the path. The body
			// keeps the exact revision/cursor integers and no routing field.
			var fields map[string]json.RawMessage
			if !id.MatchString(ident) || json.Unmarshal(b, &fields) != nil {
				return nil, invalid
			}
			route = strings.Replace(route, "{id}", ident, 1)
			delete(fields, "id")
			input = fields
		}
		if method == "GET" {
			input = nil
		}
		if op == "aiDraft" || op == "aiRetrieve" {
			// The server allows 17 s for draft generation and 15 s for
			// retrieval. Use Invoke's 20 s deadline for just these calls.
			c := m.c
			transport := *c.HTTP
			transport.Timeout = 0
			c.HTTP = &transport
			var out json.RawMessage
			err := c.Do(ctx, method, "/v1/"+route, input, &out)
			return out, err
		}
		return m.callJSON(ctx, method, route, input)
	}
	switch op {
	case "logout":
		_ = m.c.Do(ctx, "POST", "/v1/admin/logout", nil, nil)
		m.clear()
		return m.status(), nil
	case "staff":
		var staff api.Staff
		if e := m.c.Do(ctx, "GET", "/v1/admin/me", nil, &staff); e != nil {
			return nil, e
		}
		if !staff.HasRole("support") {
			return nil, api.Error{Code: "unauthorized"}
		}
		return staff, nil
	case "queue":
		return m.callJSON(ctx, "GET", "admin/support", nil)
	case "suggest", "draft":
		return m.callJSON(ctx, "POST", "admin/support/"+op, b)
	case "diagnose", "refresh":
		if !id.MatchString(ident) {
			return nil, invalid
		}
		return m.callJSON(ctx, "POST", "admin/support/"+ident+"/"+op, nil)
	}
	return m.chat(ctx, "admin/support/", op, b, ident)
}
