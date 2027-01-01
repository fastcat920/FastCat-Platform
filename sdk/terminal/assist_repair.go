package terminal

import (
	"context"
	"time"

	"fastcat.local/platform/sdk/client"
)

// Repairs only update this signed-in app's display cache or next preference.
// They cannot install profiles, reconnect a tunnel or supply a destination.
// Fetch and revalidate a private candidate before making any visible change.
func (m *Engine) repairAssistance(ctx context.Context, s assistSnapshot, op string, check func() bool) string {
	if (op != "refresh_routes" && op != "reset_selection") || !s.configOK || s.c.Token == "" || ctx.Err() != nil {
		return "failed"
	}
	if op == "reset_selection" && (s.connected || s.line == "" && s.group == "") {
		return "failed"
	}
	c := s.c
	c.Rules = nil
	short, stop := context.WithTimeout(ctx, 8*time.Second)
	defer stop()
	candidate, changed, err := c.NetworkIfChanged(short, "")
	if err != nil || !changed || len(candidate.Lines) == 0 {
		return "failed"
	}
	for _, line := range candidate.Lines {
		if line.ID == "" || line.Address == "" || line.ServerName == "" {
			return "failed"
		}
	}
	if _, err = m.roots(candidate); err != nil {
		return "failed"
	}
	invalid := client.SelectionError(candidate, s.line, s.group) != nil
	if op == "reset_selection" && (!invalid || client.SelectionError(candidate, "", "") != nil) {
		return "failed"
	}

	// Conditional read validates the candidate and detects changes made by
	// the account owner or administrator during this run. A failed check
	// discards staging and leaves the last good cache untouched.
	if !check() {
		return "failed"
	}
	if _, changed, err = c.NetworkIfChanged(short, candidate.Version); err != nil || changed {
		return "rolled_back"
	}
	if !check() {
		return "failed"
	}
	authorizedAt := time.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	if short.Err() != nil || time.Since(authorizedAt) > time.Second ||
		m.c.Token != c.Token || m.c.Base != c.Base || m.sess.PreferredLine != s.line || m.sess.PreferredGroup != s.group ||
		m.networkCache.view.Version != s.version && m.networkCache.view.Version != candidate.Version ||
		op == "reset_selection" && m.active != nil {
		return "failed"
	}
	previous := m.networkCache
	name := m.sess.PreferredName
	if op == "reset_selection" {
		m.sess.PreferredLine, m.sess.PreferredGroup, m.sess.PreferredName = "", "", ""
	}
	// The live connection has a separate cache and is never switched here.
	m.rememberNetwork(candidate, false)
	if op == "refresh_routes" {
		// Reconciliation of a legacy one-line group can change preference IDs.
		// Only the list and its display name may change on this authorization.
		if s.line != m.sess.PreferredLine || s.group != m.sess.PreferredGroup {
			m.sess.PreferredLine, m.sess.PreferredGroup, m.sess.PreferredName = s.line, s.group, name
		}
	}
	view := m.networkCache.view
	if ctx.Err() != nil || view.Version != candidate.Version || len(view.Lines) != len(candidate.Lines) ||
		op == "reset_selection" && (m.sess.PreferredLine != "" || m.sess.PreferredGroup != "" || client.SelectionError(view, "", "") != nil) {
		m.networkCache = previous
		m.sess.PreferredLine, m.sess.PreferredGroup, m.sess.PreferredName = s.line, s.group, name
		return "rolled_back"
	}
	if op == "reset_selection" {
		m.assistResetLine, m.assistResetGroup = s.line, s.group
	}
	return "done"
}
