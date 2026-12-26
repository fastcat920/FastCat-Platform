package terminal

import (
	"context"
	"fastcat.local/platform/api"
	"slices"
	"time"
)

// Keep a bounded outbox in the existing protected device session. Anonymous
// clients never create an identifier for reporting.
type pendingInstall struct {
	Transaction    string
	From, To, When int64
	Confirmed      bool
}

func (m *Engine) updateEvent(build int64, step string) {
	e := api.DesktopEvent{Build: build, Step: step}
	if m.c.Token == "" || !e.ValidFor(m.updateTarget().Platform) || slices.Contains(m.sess.Events, e) {
		return
	}
	m.sess.Events = append(m.sess.Events, e)
	if n := len(m.sess.Events); n > 16 {
		m.sess.Events = m.sess.Events[n-16:]
	}
}

func (m *Engine) armReport(tx string, build int64) {
	if m.c.Token == "" {
		return
	}
	m.sess.Install = &pendingInstall{Transaction: tx, From: m.updateTarget().Build, To: build, When: time.Now().Unix()}
}
func (m *Engine) discardInstall() {
	if a := m.sess.Install; a != nil && !a.Confirmed {
		m.sess.Install = nil
	}
	m.cancelRestart()
}
func (m *Engine) receiptReport(ctx context.Context, tx string, reverted, restore bool) {
	a := m.sess.Install
	if a == nil || tx != a.Transaction || !transactionID.MatchString(tx) || time.Since(time.Unix(a.When, 0)) > 24*time.Hour {
		return
	}
	// Defer reporting until a native installer confirms a real attempt.
	// The guard can still roll back after an initially successful launch.
	if reverted && m.updateTarget().Build == a.From {
		m.updateEvent(a.To, "installing")
		m.updateEvent(a.To, "rollback")
		m.sess.Install = nil
	} else if !reverted && m.updateTarget().Build == a.To && !a.Confirmed {
		m.updateEvent(a.To, "installing")
		m.updateEvent(a.To, "installed")
		a.Confirmed = true
	} else {
		return
	}
	if restore {
		m.updateEvent(a.To, "restoring")
	}
	// Prefer reconnecting promptly when the machine has just changed networks.
	if !restore {
		m.reportRelease(ctx, true)
	}
}
