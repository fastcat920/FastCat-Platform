package main

import (
	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/remote"
	"testing"
	"time"
)

func TestUpdateOfflineAndWithdrawal(t *testing.T) {
	a := &app{page: "update", accepted: &acceptedInstall{}, tracking: true}
	if !a.started(api.Error{Code: "config_unavailable"}) || a.started(api.Error{Code: "config_invalid"}) || a.started(errVault) {
		t.Fatal("incorrect activation result")
	}
	if p := a.updatePage(); len(p.rows) < 2 || a.tracking || a.accepted != nil {
		t.Fatal("stale transfer after withdrawal")
	}
}

func TestInstallIntent(t *testing.T) {
	a := &app{page: "update"}
	a.status.Remote = public{UpdateRevision: 3, Update: &remote.Update{Build: 9, Installation: "verified", Artifact: remote.Artifact{Format: "exe"}}}
	for _, change := range []func(){func() { a.installEpoch.Add(1) }, func() { a.status.Remote.UpdateRevision++ }, func() { a.status.Remote.Update.Build++ }, func() { a.accepted.expires = time.Now() }, func() { a.page = "home" }} {
		a.acceptInstall()
		if !a.acceptsInstall() {
			t.Fatal("no intent")
		}
		change()
		if a.acceptsInstall() {
			t.Fatal("carried over intent")
		}
	}
}
func TestUpdateControls(t *testing.T) {
	a := &app{dir: t.TempDir(), page: "login"}
	a.loadUpdatePreferences()
	if a.updatePrefs.Background || a.updatePrefs.Idle || a.updatePrefs.NoRestore {
		t.Fatal("unsafe defaults")
	}
	for _, k := range []string{"idle", "restore"} {
		if _, err := a.updateSettings(k); err != nil {
			t.Fatal(err)
		}
	}
	next := &app{dir: a.dir}
	next.loadUpdatePreferences()
	if !next.updatePrefs.Background || !next.updatePrefs.Idle || !next.updatePrefs.NoRestore {
		t.Fatal("device settings")
	}
	u := &remote.Update{Build: 4, Version: "1.2.3", Desktop: &remote.DesktopPolicy{Title: "Custom", Mode: "normal", ReminderHours: 3}}
	a.status.Remote = public{Update: u, Remind: true}
	has := func(op string) bool {
		for _, r := range a.updatePage().rows {
			if r.id == op {
				return true
			}
		}
		return false
	}
	if has("update-ignore") || !has("update-later") {
		t.Fatal("reminder")
	}
	a.page = "home"
	if a.promptUpdate(time.Now().Add(2*time.Hour)) || !a.promptUpdate(time.Now().Add(4*time.Hour)) {
		t.Fatal("reminder interval")
	}
	u.Required = true
	u.Desktop.Ignore = true
	u.Installation = "untrusted"
	if has("update-later") || has("update-ignore") || has("download") || !has("site") {
		t.Fatal("required untrusted")
	}
}
