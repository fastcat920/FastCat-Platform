package terminal

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/network/protocol"
	"fastcat.local/platform/sdk/client"
	"fastcat.local/platform/sdk/plantext"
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
	return requestJSON(ctx, m.c, method, path, in)
}

func requestJSON(ctx context.Context, c client.Client, method, path string, in any) (any, error) {
	var out json.RawMessage
	e := c.Do(ctx, method, "/v1/"+path, in, &out)
	return out, e
}

// Keep the version and receipt metadata intact. Only local parsing can
// supply native formatting, never arbitrary style or link attributes from JSON.
func nativeArticle(id string, articles []map[string]json.RawMessage) ([]map[string]json.RawMessage, error) {
	if len(articles) == 0 {
		return []map[string]json.RawMessage{}, nil
	}
	var got, body string
	if len(articles) != 1 || json.Unmarshal(articles[0]["id"], &got) != nil || got != id ||
		json.Unmarshal(articles[0]["body"], &body) != nil {
		return nil, invalid
	}
	// Never trust prebuilt spans. Both languages go through the same renderer.
	delete(articles[0], "runs_en")
	var english string
	if alt, ok := articles[0]["body_en"]; ok && json.Unmarshal(alt, &english) != nil {
		return nil, invalid
	}
	for key, text := range map[string]string{"runs": body, "runs_en": english} {
		runs := plantext.Parse(text)
		if !slices.ContainsFunc(runs, func(r plantext.Run) bool { return strings.TrimSpace(r.Text) != "" }) {
			// A filtered translation falls back to the primary text. With no
			// readable primary body, no client should acknowledge this article.
			if key == "runs_en" {
				continue
			}
			return []map[string]json.RawMessage{}, nil
		}
		encoded, err := json.Marshal(runs)
		if err != nil {
			return nil, err
		}
		articles[0][key] = encoded
	}
	return articles, nil
}

func (m *Engine) help(ctx context.Context, op string, b json.RawMessage, ident string) (any, error) {
	if op == "content" {
		var options struct{ GuideHTML, GuideReader, GuideNative, English bool }
		if err := json.Unmarshal(b, &options); err != nil {
			return nil, err
		}
		if options.GuideHTML || options.GuideReader || options.GuideNative {
			var articles []api.Article
			if err := m.c.Do(ctx, "GET", "/v1/public/content", nil, &articles); err != nil {
				return nil, err
			}
			guides := make([]map[string]any, 0, len(articles))
			for _, article := range articles {
				if article.Kind == "guide" {
					title, body := article.ReaderText(options.English)
					row := map[string]any{"id": article.ID, "kind": article.Kind, "title": title, "category": article.Category, "updated": article.Updated}
					switch {
					case options.GuideNative:
						row["runs"] = plantext.GuideRuns(body)
					case options.GuideReader:
						row["reader"] = plantext.GuidePageWithUpdate(title, body, false, article.Updated, options.English)
					default:
						row["html"] = plantext.Guide(body)
					}
					guides = append(guides, row)
				}
			}
			return guides, nil
		}
		return m.callJSON(ctx, "GET", "public/content", nil)
	}
	// A visitor credential stays in memory and is only attached to chat requests.
	c := m.c
	if c.Token == "" {
		if m.options.Desk || c.Key == nil {
			return nil, api.Error{Code: "unauthorized"}
		}
		switch c.Platform {
		case "ios", "macos", "tvos", "windows", "linux":
		default:
			return nil, api.Error{Code: "unauthorized"}
		}
		// Visitors cannot authorize account work, inspect diagnostics or
		// issue commands to the connected device, even with a live thread.
		switch op {
		case "supportOpen", "supportStatus", "supportMessages", "supportSend", "supportRead", "supportPresence", "supportImage", "supportRating":
		default:
			return nil, api.Error{Code: "forbidden"}
		}
		if m.guestChat.Expires <= time.Now().Unix() || m.guestChat.Token == "" {
			if op != "supportOpen" {
				return nil, api.Error{Code: "unauthorized"}
			}
			key, err := c.Key.PublicKey()
			if err != nil {
				return nil, err
			}
			var session api.Session
			if err := c.Do(ctx, "POST", "/v1/support/guest", map[string][]byte{"public_key": key}, &session); err != nil {
				return nil, err
			}
			if session.Token == "" || session.Expires <= time.Now().Unix() {
				return nil, invalid
			}
			m.guestChat = session
			m.startHistory(session, true)
		}
		c.Token = m.guestChat.Token
		result, err := m.memberRequest(ctx, c, op, b, ident)
		if errors.Is(err, api.Error{Code: "unauthorized"}) {
			m.guestChat = api.Session{}
		}
		return result, err
	}
	switch op {
	case "supportRemote":
		return m.remoteDecision(ctx, b)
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
	if m.history.Load() == nil {
		m.startHistory(m.sess.Session, false)
	}
	return m.memberRequest(ctx, c, op, b, ident)
}

func supportRequest(ctx context.Context, c client.Client, op string, b json.RawMessage, ident string) (any, error) {
	switch op {
	case "supportOpen":
		return requestJSON(ctx, c, "POST", "support/open", nil)
	case "supportStatus":
		return requestJSON(ctx, c, "GET", "support/status", nil)
	case "supportRating":
		return requestJSON(ctx, c, "POST", "support/rating", b)
	}
	return chatRequest(ctx, c, "support/", op, b, ident)
}
func chatRequest(ctx context.Context, c client.Client, base, op string, b json.RawMessage, ident string) (any, error) {
	switch op {
	case "supportMessages":
		return requestJSON(ctx, c, "POST", base+"messages", b)
	case "supportSend":
		return requestJSON(ctx, c, "POST", base+"send", b)
	case "supportPresence":
		// Visibility is best effort. Don't queue a full network timeout
		// ahead of an outgoing chat message.
		ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		return requestJSON(ctx, c, "POST", base+"presence", b)
	case "supportRead":
		return requestJSON(ctx, c, "POST", base+"read", b)
	case "supportImage":
		if id.MatchString(ident) {
			return requestJSON(ctx, c, "GET", base+"files/"+ident, nil)
		}
	}
	return nil, invalid
}

// The seat cannot invoke commerce, account, proxy or network operations.
// Staff calls never use member endpoints, even when the employee is also
// a paying member. A signed-in seat can only modify its own profile.
var deskRoutes = map[string]string{
	"deskAssist":        "POST admin/support/{id}/assist",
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
		login := api.Login{Name: m.options.Name, Email: email, Password: password, Public: pub}
		request := struct {
			api.Login
			DeskApp bool `json:"desk_app"`
		}{login, true}
		e = m.c.Do(ctx, "POST", "/v1/staff/login", request, &auth)
		// Older panels reject unknown fields before checking the password.
		if errors.Is(e, api.Error{Code: "invalid_input"}) {
			e = m.c.Do(ctx, "POST", "/v1/staff/login", login, &auth)
		}
		if e != nil {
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
		if op == "deskHeartbeat" {
			var out json.RawMessage
			if err := m.c.Do(ctx, method, "/v1/"+route, input, &out); err != nil {
				return nil, err
			}
			var beat struct {
				Expires int64 `json:"session_expires"`
			}
			if json.Unmarshal(out, &beat) == nil && beat.Expires > m.sess.Session.Expires {
				m.sess.Session.Expires = beat.Expires
			}
			return out, nil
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
	return chatRequest(ctx, m.c, "admin/support/", op, b, ident)
}
