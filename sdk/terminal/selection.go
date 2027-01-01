package terminal

import (
	"context"
	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/client"
)

// Preference is intent, not permission. A fresh signed-in network decides
// whether it can be used. A vanished group never becomes global automatic.
func (s *saved) reconcile(n api.Network) {
	if s.PreferredGroup != "" {
		s.PreferredLine = ""
		members := client.Members(n, s.PreferredGroup)
		if len(members) == 1 && members[0].ID == s.PreferredGroup {
			s.PreferredLine, s.PreferredGroup, s.PreferredName = members[0].ID, "", members[0].Name
			return
		}
		for _, g := range n.Groups {
			if g.ID == s.PreferredGroup {
				s.PreferredName = g.Name
				if s.PreferredName == "" {
					s.PreferredName = g.ID
				}
				return
			}
		}
		return
	}
	if s.PreferredLine == "" {
		s.PreferredName = ""
		return
	}
	for _, l := range n.Lines {
		if l.ID == s.PreferredLine {
			s.PreferredName = l.Name
			return
		}
	}
}

func (m *Engine) selectRoute(ctx context.Context, line, group string, validateOnly bool) (any, error) {
	if line != "" && group != "" {
		return nil, invalid
	}
	same := m.sess.PreferredLine == line && m.sess.PreferredGroup == group
	if same && !validateOnly && m.active != nil {
		return m.status(), nil
	}
	n, err := m.c.Network(ctx)
	if err != nil {
		return nil, err
	}
	if err = client.SelectionError(n, line, group); err != nil {
		return nil, err
	}
	if validateOnly {
		return publicNetwork(n), nil
	}
	m.assistResetLine, m.assistResetGroup = "", ""
	m.sess.PreferredLine, m.sess.PreferredGroup, m.sess.PreferredName = line, group, ""
	m.rememberNetwork(n, false)
	m.sess.reconcile(n)
	if m.active != nil {
		selected, e := m.active.Switch(ctx, n, m.sess.PreferredLine, m.sess.PreferredGroup)
		if e != nil {
			m.stop()
			return nil, e
		}
		m.line = selected
	}
	return m.status(), nil
}
