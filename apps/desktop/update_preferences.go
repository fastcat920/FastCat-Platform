package main

import (
	"encoding/json"
	"errors"
	"fastcat.local/platform/internal/desktopupdate"
	"fastcat.local/platform/internal/staging"
	"os"
	"path/filepath"
	"time"
)

// Preferences stay on this machine. A publisher cannot opt a user into
// background downloads or unattended installation.
type updatePreferences struct {
	Background, Idle, NoRestore bool
	FailedBuild                 int64
}

func (a *app) loadUpdatePreferences() {
	var p updatePreferences
	if b, e := os.ReadFile(filepath.Join(a.dir, "update-settings.json")); e == nil && len(b) < 512 && json.Unmarshal(b, &p) == nil {
		a.updatePrefs = p
	}
	if r := a.receipt; r != nil && r.Rollback {
		a.updatePrefs.FailedBuild = r.To
		raw, _ := json.Marshal(a.updatePrefs)
		_ = atomicFile(filepath.Join(a.dir, "update-settings.json"), raw)
	}
}
func (a *app) updateSettings(arg string) (page, error) {
	v := a.updatePrefs
	switch arg {
	case "":
	case "background":
		v.Background = !v.Background
		if !v.Background {
			v.Idle = false
		}
	case "idle":
		v.Idle = !v.Idle
		if v.Idle {
			v.Background = true
		}
	case "restore":
		v.NoRestore = !v.NoRestore
	default:
		return page{}, errors.New("invalid_input")
	}
	if arg != "" {
		b, _ := json.Marshal(v)
		if atomicFile(filepath.Join(a.dir, "update-settings.json"), b) != nil {
			return page{}, errVault
		}
		a.updatePrefs = v
	}
	a.page = "update-settings"
	p := a.frame(tr("更新设置"))
	p.button(yn(v.Background, "✓  ", "○  ")+tr("后台下载更新"), "update-pref:background")
	p.note(tr("后台下载可能使用当前网络的流量。"))
	p.button(yn(v.Idle, "✓  ", "○  ")+tr("空闲且已断开连接时自动安装"), "update-pref:idle")
	p.note(tr("仅自动安装经过签名验证且允许静默安装的更新。"))
	p.button(yn(!v.NoRestore, "✓  ", "○  ")+tr("更新后恢复原连接"), "update-pref:restore")
	p.button(tr("返回"), yn(a.status.Logged, "profile", "login"))
	return p, nil
}
func (a *app) promptUpdate(now time.Time) bool {
	r := a.status.Remote
	u := r.Update
	if u == nil {
		a.tracking = false
		return false
	}
	if !a.restoreAt.IsZero() && !u.Required {
		return false
	}
	interval := 24 * time.Hour
	if u.Desktop != nil {
		interval = time.Duration(u.Desktop.ReminderHours) * time.Hour
	}
	due := u.Required || r.Remind && (a.warned != u.Build || now.Sub(a.warnedAt) >= interval)
	if (r.Remind || u.Required) && u.Desktop != nil && u.Desktop.Background && a.updatePrefs.Background && u.Installation == "verified" && a.core != nil && a.backgroundBuild != u.Build {
		a.backgroundBuild = u.Build
		var p staging.Progress
		if a.transferAction("updateStart", &p) == nil {
			a.tracking = p.State == "downloading" || p.State == "ready"
		}
	}
	if a.tracking && a.core != nil {
		var p staging.Progress
		if a.transferAction("updateState", &p) != nil {
			a.tracking = false
			return false
		}
		a.tracking = p.State == "downloading"
		if p.State == "ready" && a.backgroundReady != u.Build {
			a.backgroundReady = u.Build
			if r.Remind {
				due = true
			}
		}
	}
	// Never interrupt a form with an optional reminder. Required releases
	// and a manual check have their own explicit paths.
	if !u.Required && a.page != "home" && a.page != "profile" && a.page != "login" && a.page != "" {
		return false
	}
	if !u.Required && u.Desktop != nil && u.Desktop.Mode == "silent" && a.updatePrefs.Idle && (a.tracking || a.canInstallSilently()) {
		return false
	}
	return due
}

func (a *app) canInstallSilently() bool {
	u := a.status.Remote.Update
	return a.restoreAt.IsZero() && u != nil && u.Build != a.updatePrefs.FailedBuild && u.Build != a.idleTried && u.Build == a.backgroundReady && a.status.Remote.Remind && !u.Required &&
		a.updatePrefs.Background && a.updatePrefs.Idle && !a.status.Connected && !a.status.Recovering &&
		a.page == "home" && a.confirm == nil && desktopupdate.Portable(*u) && desktopupdate.Available(*u) && u.Desktop != nil && u.Desktop.Mode == "silent" && u.Desktop.Background
}
