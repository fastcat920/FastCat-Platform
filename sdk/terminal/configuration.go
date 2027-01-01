package terminal

import (
	"context"
	"errors"
	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/remote"
	"time"
)

// SavedRemote is separate from the user's session. Native hosts persist only
// the signed public envelope and re-verify it on every launch, even offline.
func (m *Engine) SavedRemote() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.feed == nil {
		return ""
	}
	return string(m.feed.Raw)
}

// RemoteRevision lets native stores persist a verified change after any
// operation, without copying the document over the binding on every poll.
func (m *Engine) RemoteRevision() int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.feed == nil {
		return 0
	}
	return m.feed.Last.Revision
}

func configError(e error) error {
	code := "config_unavailable"
	switch {
	case errors.Is(e, remote.ErrConflict):
		code = "config_conflict"
	case errors.Is(e, remote.ErrRollback):
		code = "config_rollback"
	case errors.Is(e, remote.ErrSignature), errors.Is(e, remote.ErrInvalid):
		code = "config_invalid"
	case errors.Is(e, remote.ErrExpired):
		code = "config_expired"
	}
	return api.Error{Code: code}
}
func (m *Engine) refreshConfig(ctx context.Context, now time.Time) error {
	if m.feed == nil {
		return invalid
	}
	if e := m.feed.Refresh(ctx, m.c.HTTP.Transport, now); e != nil {
		return configError(e)
	}
	m.applyConfig()
	return nil
}

// ObserveRemote merges the other process' signed envelope without reading
// credentials or changing the user's session. An authenticated expired revision
// can raise the rollback floor, but cannot re-enable old grants.
func (m *Engine) ObserveRemote(raw string) {
	if raw == "" || len(raw) > remote.MaxSize {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.feed == nil || raw == string(m.feed.Raw) {
		return
	}
	prev := m.feed.Last.Revision
	m.feed.Restore([]byte(raw), time.Now())
	if m.feed.Last.Revision > prev {
		m.applyConfig()
	}
}
func (m *Engine) applyConfig() {
	if m.c.Base != m.feed.Last.API || !m.feed.Last.Fresh(time.Now()) {
		m.cancelLatency()
	}
	m.c.Base = m.feed.Last.API
	if m.c.Origins != nil {
		m.c.Origins.Set(m.feed.Last.APIs, m.feed.Last.Expires)
	}
	if m.transfer != nil && (!m.feed.Last.Fresh(time.Now()) || !m.transfer.Matches(m.targetUpdate(m.feed.Last))) {
		m.transfer.Stop()
		m.transfer = nil
	}
	if m.active != nil {
		m.active.ApplyEndpoint(m.c.Base, time.Unix(m.feed.Last.Expires, 0))
	}
}
func (m *Engine) refreshPanel(ctx context.Context, force bool) error {
	if m.options.Desk {
		return nil
	}
	interval := time.Minute
	if remote.DirectDesktop(m.updateTarget().Platform) {
		interval = 5 * time.Minute
	}
	if !force && m.panelBase == m.c.Base && (m.signup.Catalog != nil && time.Since(m.panelChecked) < interval || time.Since(m.panelAttempt) < 15*time.Second) {
		return nil
	}
	m.panelAttempt = time.Now()
	m.panelBase = m.c.Base
	sub, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var policy publicSignup
	c := m.c
	c.Key = nil
	c.Token = ""
	if err := c.Do(sub, "GET", "/v1/public/features", nil, &policy); err != nil {
		return api.Error{Code: "config_unavailable"}
	}
	if policy.Enabled == nil || policy.Catalog != nil && policy.Catalog.Validate() != nil {
		return api.Error{Code: "config_invalid"}
	}
	if f := policy.Features; f != nil && (!f.Links.Valid() || f.Revision < 1 || f.Latency != "" && f.Latency != "icon" && f.Latency != "number") {
		return api.Error{Code: "config_invalid"}
	}
	if prev := m.signup.Catalog; prev != nil && prev.Owns(m.updateTarget().Platform) && (policy.Catalog == nil || !policy.Catalog.Owns(m.updateTarget().Platform) || policy.Catalog.Revision < prev.Revision) {
		return api.Error{Code: "config_rollback"}
	}
	m.signup = policy
	if !m.effectiveFeatures().Support {
		m.history.Swap(nil).stop(true)
	}
	m.panelAttempt = time.Time{}
	m.panelChecked = time.Now()
	if m.transfer != nil && !m.transfer.Matches(m.targetUpdate(m.feed.Last)) {
		m.transfer.Stop()
		m.transfer = nil
	}
	m.reportRelease(ctx, false)
	return nil
}
func (m *Engine) canRegister() bool {
	if m.signup.Enabled != nil {
		return *m.signup.Enabled
	}
	return m.feed.Last.Features.Registration
}
func (m *Engine) effectiveFeatures() remote.Features {
	f := m.feed.Last.Features
	f.Registration = m.canRegister()
	if p := m.signup.Features; p != nil {
		f.Support = p.Support
		if p.Latency != "" {
			f.Latency = p.Latency
		}
	}
	return f
}

// No legacy login in the help desk, diagnostics or direct-base clients.
func (m *Engine) canExchangeLegacy() bool {
	now := time.Now()
	return !m.options.Desk && m.options.TestTarget == "" && m.c.Token == "" &&
		m.feed != nil && m.feed.Last.Fresh(now) && m.feed.Last.API == m.c.Base &&
		m.panelBase == m.c.Base && m.signup.LegacyLoginUntil > now.Unix()
}

func (m *Engine) remoteView() map[string]any {
	if m.feed == nil {
		return nil
	}
	d := m.feed.Last
	features := m.effectiveFeatures()
	result := map[string]any{"legacy_login": m.canExchangeLegacy(), "invite_required": m.signup.Invite, "verify_email": m.signup.Verify, "revision": d.Revision, "source": m.feed.Source, "expires": d.Expires, "digest": d.Digest(), "sites": d.Sites, "privacy": d.Privacy, "terms": d.Terms, "features": features, "version": m.options.Target.Version, "build": m.options.Target.Build, "platform": m.options.Target.Platform}
	if f := m.signup.Features; f != nil {
		if f.Links.Site != "" {
			result["sites"] = []string{f.Links.Site}
		}
		if f.Links.Privacy != "" {
			result["privacy"] = f.Links.Privacy
		}
		if f.Links.Terms != "" {
			result["terms"] = f.Links.Terms
		}
		result["hide_store"] = !f.Store
		result["hide_invite"] = !f.Invite
	}
	if !m.options.Desk {
		v := m.targetUpdate(d)
		result["update"] = v
		result["update_revision"] = m.updateRevision()
		result["remind"] = v != nil && (v.Required || v.Build != m.sess.MutedBuild || time.Now().Unix() >= m.sess.MutedUntil)
	}
	return result
}
func (m *Engine) configure(ctx context.Context, op string) error {
	if m.feed == nil {
		return invalid
	}
	now := time.Now()
	// A valid signed cache keeps working during a short outage. Coalesce
	// automatic retries from startup, lifecycle events and heartbeat calls.
	// A manual check and expiration always bypass this delay.
	delayed := !m.autoFailed.IsZero() && !now.Before(m.autoFailed) && now.Sub(m.autoFailed) < 15*time.Second
	if op == "remote" || !m.feed.Last.Fresh(now) || ((m.feed.Due(now) || m.c.Origins != nil && m.c.Origins.Exhausted() && now.Sub(m.feed.Checked) >= 15*time.Second) && !delayed) {
		if e := m.refreshConfig(ctx, now); e != nil {
			if op == "remote" || !m.feed.Last.Fresh(time.Now()) {
				return e
			}
			m.autoFailed = time.Now()
		} else {
			m.autoFailed = time.Time{}
		}
	}
	if !m.feed.Last.Fresh(time.Now()) {
		return configError(remote.ErrExpired)
	}
	return nil
}
