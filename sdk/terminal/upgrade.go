package terminal

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/staging"
	"fastcat.local/platform/sdk/remote"
)

func (m *Engine) updateTarget() remote.Target {
	target := m.options.Target
	if target.Platform == "macos" && m.options.SystemTunnel {
		target = remote.Host("macos-store", target.Version, target.Build)
	}
	return target
}
func (m *Engine) panelManaged() bool {
	return m.signup.Catalog != nil && m.signup.Catalog.Owns(m.updateTarget().Platform)
}
func (m *Engine) updateRevision() int64 {
	if m.panelManaged() {
		return m.signup.Catalog.Revision
	}
	return m.feed.Last.Revision
}
func (m *Engine) targetUpdate(d remote.Document) *remote.Update {
	if m.panelManaged() {
		d = remote.Document{Deployment: remote.PanelDeployment, Releases: m.signup.Catalog.Releases}
	}
	t := m.updateTarget()
	u := d.Check(t, m.sess.Device)
	if u != nil && u.Desktop != nil && u.Desktop.AutoInstall {
		system := ""
		if u.Proof != nil && u.Proof.MinimumOS != "" {
			system = remote.SystemVersion()
		}
		u.Installation = u.InstallationStatus(remote.DesktopKey, t, system)
	}
	return u
}

func (m *Engine) reportRelease(ctx context.Context, force bool) {
	if m.signup.Catalog == nil || m.c.Token == "" || m.options.Desk || !force && (time.Now().Before(m.reportRetry) || len(m.sess.Events) == 0 && time.Since(m.reported) < 15*time.Minute) {
		return
	}
	sub, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	body := map[string]any{"target": m.updateTarget(), "downloaded": m.sess.Downloaded, "mutedBuild": m.sess.MutedBuild, "mutedUntil": m.sess.MutedUntil}
	if len(m.sess.Events) > 0 {
		body["events"] = m.sess.Events
	}
	if m.c.Do(sub, "POST", "/v1/account/release-report", body, nil) == nil {
		m.sess.Events = nil
		m.reported = time.Now()
		m.reportRetry = time.Time{}
	} else {
		// A failed, queued report must not block every UI heartbeat.
		m.reportRetry = time.Now().Add(time.Minute)
	}
}
func (m *Engine) muteRelease(ctx context.Context, op string, b json.RawMessage) (any, error) {
	var req struct {
		Build int64 `json:"build"`
	}
	if m.feed == nil || m.options.Desk || remote.Decode(b, &req) != nil {
		return nil, invalid
	}
	v := m.targetUpdate(m.feed.Last)
	if v == nil || v.Build != req.Build || v.Required {
		return nil, invalid
	}
	hours, ignore := v.Reminder()
	if op == "updateIgnore" && !ignore {
		return nil, invalid
	}
	m.sess.MutedBuild = v.Build
	m.sess.MutedUntil = time.Now().Add(time.Duration(hours) * time.Hour).Unix()
	if op == "updateIgnore" {
		m.sess.MutedUntil = 253402300799
	}
	m.rememberNotice()
	m.reportRelease(ctx, true)
	return m.remoteView(), nil
}

// Signed-out hosts do not persist a session. Remember only a build
// and a deadline on this device. Required releases always override this file.
type desktopNotice struct{ Build, Until int64 }

func (m *Engine) noticePath() string {
	if !m.updateTarget().Valid() || m.options.Desk || !filepath.IsAbs(m.options.UpdateDir) {
		return ""
	}
	return filepath.Join(m.options.UpdateDir, "notice.json")
}
func (m *Engine) restoreNotice() {
	path := m.noticePath()
	if path == "" || m.sess.MutedBuild != 0 {
		return
	}
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() > 256 {
		return
	}
	b, err := os.ReadFile(path)
	var n desktopNotice
	if err == nil && json.Unmarshal(b, &n) == nil && n.Build > 0 && n.Until > time.Now().Unix() {
		m.sess.MutedBuild = n.Build
		m.sess.MutedUntil = n.Until
	}
}
func (m *Engine) rememberNotice() {
	path := m.noticePath()
	if path == "" || os.MkdirAll(m.options.UpdateDir, 0700) != nil {
		return
	}
	if st, e := os.Lstat(m.options.UpdateDir); e != nil || !st.IsDir() {
		return
	}
	f, err := os.CreateTemp(m.options.UpdateDir, ".notice-*")
	if err != nil {
		return
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(desktopNotice{m.sess.MutedBuild, m.sess.MutedUntil})
	if f.Close() == nil && err == nil {
		_ = os.Rename(f.Name(), path)
	}
}

// The host supplies only a revision and build from the UI. Neither paths,
// download URLs nor checksums are accepted from untrusted bridge arguments.
func (m *Engine) upgrade(ctx context.Context, op string, b json.RawMessage) (any, error) {
	platform := m.updateTarget().Platform
	if m.feed == nil || m.options.Desk || (!remote.DirectDesktop(platform) && platform != "android") || !filepath.IsAbs(m.options.UpdateDir) {
		return nil, invalid
	}
	if op == "updateCancel" {
		m.transfer.Stop()
		m.transfer = nil
		return m.transfer.Snapshot(), nil
	}
	var intent struct {
		Revision int64 `json:"revision"`
		Build    int64 `json:"build"`
	}
	if remote.Decode(b, &intent) != nil || intent.Revision < 1 || intent.Build < 1 {
		return nil, invalid
	}
	if (op == "updateStart" || op == "updateReady") && m.panelManaged() {
		if err := m.refreshPanel(ctx, true); err != nil {
			return nil, err
		}
	} else if op == "updateReady" {
		// Installation is an explicit action. Observe withdrawals even inside
		// the five-minute cache window. Only a transport outage may fall back
		// to a still-valid signed cache, never a conflict or invalid signature.
		if err := m.configure(ctx, "remote"); err != nil {
			var code api.Error
			if !errors.As(err, &code) || code.Code != "config_unavailable" || !m.feed.Last.Fresh(time.Now()) {
				return nil, err
			}
		}
	} else if op == "updateStart" {
		if err := m.configure(ctx, op); err != nil {
			return nil, err
		}
	}
	d := m.feed.Last
	v := m.targetUpdate(d)
	if !d.Fresh(time.Now()) || v == nil || v.Build != intent.Build || m.updateRevision() != intent.Revision {
		if !d.Fresh(time.Now()) || !m.transfer.Matches(v) {
			m.transfer.Stop()
			m.transfer = nil
		}
		return nil, api.Error{Code: "update_changed"}
	}
	if v.Installation != "" && v.Installation != "verified" {
		m.transfer.Stop()
		m.transfer = nil
		return nil, api.Error{Code: "update_" + v.Installation}
	}
	if _, err := staging.Name(*v); err != nil {
		return nil, invalid
	}
	if !m.transfer.Matches(v) {
		m.transfer.Stop()
		m.transfer = nil
	}
	p := m.transfer.Snapshot()
	switch op {
	case "updateStart":
		if p.State != "downloading" && p.State != "ready" {
			if v.Desktop != nil || v.Prompt != nil {
				m.updateEvent(v.Build, "downloading")
			}
			m.transfer = staging.Start(m.options.UpdateDir, *v, m.c.HTTP.Transport)
			p = m.transfer.Snapshot()
		}
	case "updateReady":
		if p.State != "ready" {
			return nil, invalid
		}
		path, err := staging.Check(ctx, m.options.UpdateDir, *v)
		if err != nil || !d.Fresh(time.Now()) {
			m.transfer.Stop()
			m.transfer = nil
			return nil, api.Error{Code: "update_changed"}
		}
		p.Path = path
	}
	if p.State == "failed" && (v.Desktop != nil || v.Prompt != nil) {
		m.updateEvent(v.Build, "download_failed")
	}
	if p.State == "ready" && v.Build != m.sess.Downloaded {
		if v.Desktop != nil || v.Prompt != nil {
			m.updateEvent(v.Build, "verified")
		}
		m.sess.Downloaded = v.Build
		m.reportRelease(ctx, true)
	}
	return p, nil
}
