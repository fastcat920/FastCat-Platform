package terminal

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"regexp"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/client"
	"fastcat.local/platform/sdk/remote"
)

const restartWindow = 15 * time.Minute

var transactionID = regexp.MustCompile("^[0-9a-f]{32}$")
var restartBackoff = [...]int{2, 5, 10, 20}

// Stored only alongside the device session in Keychain, Credential Manager
// or Secret Service. No password, subscription, grant or node address.
type restartTicket struct {
	Transaction, Platform, Device, SessionHash string
	From, To, Created                          int64
	Line, Group, Mode                          string
	System                                     bool
}
type restoreAttempt struct {
	ticket   restartTicket
	failures int
	after    time.Time
}

func (m *Engine) cancelRestart() { m.restoring = nil; m.sess.Restart = nil }
func (m *Engine) validRestart(r restartTicket) bool {
	now := time.Now()
	return m.c.Token != "" && r.Device != "" && r.Device == m.sess.Session.Device && r.SessionHash == api.Hash([]byte(m.c.Token)) &&
		m.sess.Session.Expires > now.Unix() && m.sess.Session.Token == m.c.Token &&
		r.Platform == m.updateTarget().Platform && remote.DirectDesktop(r.Platform) && r.To > r.From &&
		r.Created <= now.Unix() && now.Sub(time.Unix(r.Created, 0)) < restartWindow &&
		transactionID.MatchString(r.Transaction) && (r.Line == "" || r.Group == "") &&
		(r.Mode == "proxy" || (r.Mode == "adapter" || r.Mode == "tun") && !r.System && r.Platform != "macos")
}
func (m *Engine) captureRestart(transaction string, u *remote.Update, restore bool) bool {
	m.cancelRestart()
	if !restore || u == nil || u.Desktop == nil || !u.Desktop.ResumeVPN || m.active == nil || m.proxyWarning {
		return false
	}
	line, group, ok := m.active.RestartSelection()
	if !ok {
		return false
	}
	r := restartTicket{Transaction: transaction, Platform: m.updateTarget().Platform, From: m.updateTarget().Build, To: u.Build, Line: line, Group: group, Created: time.Now().Unix(), Device: m.sess.Session.Device, SessionHash: api.Hash([]byte(m.c.Token))}
	switch {
	case m.adapter != nil && m.adapter.Live():
		r.Mode = "adapter"
		if m.releaseUplink != nil {
			r.Mode = "tun"
		}
	case m.proxy != nil:
		r.Mode = "proxy"
		r.System = m.lease != nil && m.lease.Active()
	default:
		return false
	}
	if !m.validRestart(r) {
		return false
	}
	m.sess.Restart = &r
	return true
}

// Consume in a separate invocation. The host flushes this removal to the
// protected store before any connection, even when the first attempt fails.
func (m *Engine) takeRestart(tx string, rollback bool) bool {
	r := m.sess.Restart
	m.cancelRestart()
	if r == nil || m.active != nil || m.proxyWarning || !m.validRestart(*r) || r.Transaction != tx {
		return false
	}
	expected := r.To
	if rollback {
		expected = r.From
	}
	if m.updateTarget().Build != expected {
		return false
	}
	m.restoring = &restoreAttempt{ticket: *r}
	return true
}
func (m *Engine) restart(ctx context.Context, op string, b json.RawMessage) (any, error) {
	if m.feed == nil || m.options.Desk || !remote.DirectDesktop(m.updateTarget().Platform) {
		return nil, invalid
	}
	switch op {
	case "updateFailed":
		var req struct {
			Revision int64 `json:"revision"`
			Build    int64 `json:"build"`
		}
		if remote.Decode(b, &req) != nil || !m.panelManaged() || req.Revision != m.updateRevision() {
			return nil, invalid
		}
		u := m.targetUpdate(m.feed.Last)
		if u == nil || u.Installation != "verified" || u.Build != req.Build {
			return nil, invalid
		}
		m.discardInstall()
		m.updateEvent(u.Build, "installing")
		m.updateEvent(u.Build, "install_failed")
		m.reportRelease(ctx, true)
		return m.status(), nil
	case "updateDiscard":
		m.discardInstall()
		return m.status(), nil
	case "updateShutdown":
		m.stop()
		return m.status(), nil
	case "updateArm":
		var req struct {
			Revision    int64  `json:"revision"`
			Build       int64  `json:"build"`
			Transaction string `json:"transaction"`
			Restore     bool   `json:"restore"`
			Silent      bool   `json:"silent"`
		}
		if remote.Decode(b, &req) != nil || !transactionID.MatchString(req.Transaction) || !m.panelManaged() {
			return nil, invalid
		}
		intent, _ := json.Marshal(map[string]int64{"revision": req.Revision, "build": req.Build})
		if _, err := m.upgrade(ctx, "updateReady", intent); err != nil {
			return nil, err
		}
		u := m.targetUpdate(m.feed.Last)
		if u == nil || u.Installation != "verified" || u.Desktop == nil {
			return nil, invalid
		}
		if req.Silent && (m.active != nil || m.restoring != nil || u.Required || u.Desktop.Mode != "silent" || !u.Desktop.Background) {
			return nil, api.Error{Code: "update_busy"}
		}
		m.armReport(req.Transaction, u.Build)
		return map[string]bool{"restore": m.captureRestart(req.Transaction, u, req.Restore)}, nil
	case "updateResume":
		var req struct {
			Transaction string `json:"transaction"`
			Rollback    bool   `json:"rollback"`
		}
		if remote.Decode(b, &req) != nil {
			return nil, invalid
		}
		pending := m.takeRestart(req.Transaction, req.Rollback)
		m.receiptReport(ctx, req.Transaction, req.Rollback, pending)
		return map[string]bool{"pending": pending}, nil
	case "updateReconnect":
		return m.reconnect(ctx)
	}
	return nil, invalid
}
func canRetryRestart(e error) bool {
	var apiErr api.Error
	if errors.As(e, &apiErr) {
		switch apiErr.Code {
		case "unavailable", "timeout", "config_unavailable", "group_unreachable", "network_unavailable":
			return true
		}
		return false
	}
	var ne net.Error
	return errors.Is(e, context.DeadlineExceeded) || errors.As(e, &ne) || errors.Is(e, io.EOF) || errors.Is(e, io.ErrUnexpectedEOF) || errors.Is(e, client.ErrUnavailable)
}

// DesktopSystemProxy applies to a user desktop connection, never a test
// target, packet tunnel or virtual adapter. Old "proxy" preferences and
// restart tickets no longer opt out of the desktop proxy lease.
func DesktopSystemProxy(mode string, lab bool) bool {
	return mode == "proxy" && !lab
}

func (r restartTicket) connectionOptions(lab bool) map[string]any {
	return map[string]any{"line": r.Line, "group": r.Group, "mode": r.Mode, "system": DesktopSystemProxy(r.Mode, lab)}
}

func (m *Engine) reconnect(ctx context.Context) (any, error) {
	a := m.restoring
	if a == nil || !m.validRestart(a.ticket) || m.active != nil || m.proxyWarning {
		m.restoring = nil
		return nil, invalid
	}
	if d := time.Until(a.after); d > 0 {
		return map[string]int{"retry": int(d/time.Second) + 1}, nil
	}
	m.restoring = nil
	r := a.ticket
	// Pull current entitlements and the line snapshot through the normal
	// signed connection path. A missing group is never changed to global.
	err := m.configure(ctx, "updateReconnect")
	if err == nil {
		err = m.refreshPanel(ctx, true)
	}
	if err == nil {
		options := r.connectionOptions(m.options.TestTarget != "")
		args, _ := json.Marshal(options)
		if _, err = m.run(ctx, "connect", args); err == nil {
			m.sess.PreferredLine, m.sess.PreferredGroup = r.Line, r.Group
			m.updateEvent(r.To, "restored")
			m.reportRelease(ctx, true)
			return map[string]any{"state": m.status(), "mode": r.Mode, "system": options["system"]}, nil
		}
	}
	if canRetryRestart(err) && a.failures < len(restartBackoff) && m.validRestart(r) && m.active == nil {
		delay := restartBackoff[a.failures]
		a.failures++
		a.after = time.Now().Add(time.Duration(delay) * time.Second)
		m.restoring = a
		return map[string]int{"retry": delay}, nil
	}
	m.updateEvent(r.To, "restore_failed")
	m.reportRelease(ctx, true)
	return nil, err
}
