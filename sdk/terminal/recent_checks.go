package terminal

import (
	"encoding/json"
	"slices"
	"time"
)

// Result rows stay in the running account's memory. They are never written
// to the settings, shared keychain or the diagnostic log.
type recentCheck struct {
	at             time.Time
	actual, domain string
	connected      bool
	snapshot       map[string]any
}
type historyRequest struct {
	Page, Domain, Actual   string
	Connected, Full, Speed bool
}

func (m *Engine) rememberCheck(op string, input json.RawMessage, report map[string]any) {
	if op != "lineCheck" && op != "toolStatus" {
		return
	}
	var in historyRequest
	if json.Unmarshal(input, &in) != nil || op == "lineCheck" && (!in.Full || in.Speed) {
		return
	}
	if m.reports == nil {
		m.reports = make(map[string]recentCheck)
	}
	m.reports[op] = recentCheck{time.Now(), in.Actual, in.Domain, in.Connected, report}
}
func (m *Engine) readCheck(b json.RawMessage) (any, error) {
	var in historyRequest
	if json.Unmarshal(b, &in) != nil || in.Page != "lineCheck" && in.Page != "toolStatus" {
		return nil, invalid
	}
	recent := m.reports[in.Page]
	if recent.snapshot == nil || time.Since(recent.at) >= 10*time.Minute || in.Connected != recent.connected || recent.actual != in.Actual || recent.domain != in.Domain {
		delete(m.reports, in.Page)
		return map[string]any{}, nil
	}
	return recent.snapshot, nil
}
func (m *Engine) mediaOptions(names []string) map[string]any {
	var selected []string
	for _, name := range names {
		if slices.Contains(m.sess.Tools.Media, name) {
			selected = append(selected, name)
		}
	}
	return map[string]any{"configured": true, "services": names, "selected": selected, "custom": !m.sess.Tools.MediaFull && len(selected) > 0}
}

// Changing the selector does not run probes. Full mode preserves the
// previous custom selection, even if that selection included every item.
func (m *Engine) changeMediaMode(b json.RawMessage) (any, error) {
	var in struct {
		Custom   bool
		Services []string
	}
	if json.Unmarshal(b, &in) != nil || len(m.mediaNames) == 0 {
		return nil, invalid
	}
	if in.Custom {
		selected := make([]string, 0, len(m.mediaNames))
		for _, name := range m.mediaNames {
			if slices.Contains(in.Services, name) {
				selected = append(selected, name)
			}
		}
		if len(selected) == 0 || len(selected) != len(in.Services) {
			return nil, invalid
		}
		m.sess.Tools.Media = selected
	}
	m.sess.Tools.MediaFull = !in.Custom
	m.lastMedia = mediaHistory{}
	if m.profiles != nil && m.sess.Session.Device != "" {
		m.profiles[m.sess.toolKey()] = m.sess.Tools
	}
	return m.mediaOptions(m.mediaNames), nil
}
