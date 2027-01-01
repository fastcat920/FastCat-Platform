package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fastcat.local/platform/api"
)

func TestFCBoardDesktopProjection(t *testing.T) {
	base := t.TempDir()
	if oldAppDirectory("windows", base) != filepath.Join(base, "com.follow", "FastCat") || oldAppDirectory("linux", base) != filepath.Join(base, "FastCat") || oldAppDirectory("linux", "relative") != "" || oldAppDirectory("macos", base) != "" {
		t.Fatal("unsupported desktop source")
	}
	dir := filepath.Join(base, "com.fastcat.app")
	if e := os.Mkdir(dir, 0700); e != nil {
		t.Fatal(e)
	}
	if oldAppDirectory("linux", base) != dir {
		t.Fatal("XDG path")
	}
	path := filepath.Join(dir, "shared_preferences.json")
	token := strings.Repeat("synthetic", 7)
	real := `{"flutter.xboard_token":"` + token + `","unrelated":"ignore","xboard_token":"wrong"}`
	for _, tt := range []struct{ raw, want string }{
		{real, token},
		{`{"unrelated":"` + token + `"}`, ""},
		{`{"flutter.xboard_token":123}`, ""},
		{`{"flutter.xboard_token":"` + token + `","flutter.xboard_token":"` + token + `"}`, ""},
		{`{"flutter.xboard_token":"short"}`, ""},
		{real + real, ""},
	} {
		if e := os.WriteFile(path, []byte(tt.raw), 0600); e != nil {
			t.Fatal(e)
		}
		if got := readOldAppLogin(oldAppPreferences(dir)); got != tt.want {
			t.Fatal("preference projection")
		}
		b, e := os.ReadFile(path)
		if e != nil || string(b) != tt.raw {
			t.Fatal("edited old settings")
		}
	}
	if e := os.Truncate(path, prefsMax+1); e != nil {
		t.Fatal(e)
	}
	if oldAppPreferences(dir) != "" {
		t.Fatal("large file")
	}
	fake := filepath.Join(base, "symlink")
	if os.Symlink(dir, fake) == nil && oldAppPreferences(fake) != "" {
		t.Fatal("followed symlink")
	}
	if deviceCountText(3, 0) != "3 / "+tr("不限设备") || deviceCountText(3, 4) != "3 / 4" {
		t.Fatal("wrong device label")
	}
}

func TestFCBoardDesktopMigratedProfile(t *testing.T) {
	a := app{page: "profile"}
	a.overview.Devices = []api.Device{
		{ID: "here", Current: true, State: "online"},
		{ID: "offline", State: "offline"},
		{ID: "old", State: "removed"},
		{ID: "expired", SessionState: "expired"},
		{ID: "out", SessionState: "signed_out"},
	}
	a.overview.RemovedDevices = []api.Device{{ID: "archived", State: "removed"}}
	for _, tcase := range []struct {
		limit     int
		want, max string
	}{
		{0, "2 / " + tr("不限设备"), tr("无限制")},
		{4, "2 / 4", "4"},
	} {
		a.overview.Account.Devices = tcase.limit
		var foundDevices, foundTraffic int
		for _, row := range a.profile().rows {
			switch row.id {
			case "devices":
				foundDevices++
				if row.value != tcase.want {
					t.Errorf("device counter: got %q, want %q", row.value, tcase.want)
				}
			case "traffic":
				foundTraffic++
				if row.text != tr("流量明细") {
					t.Error("traffic history label")
				}
			}
		}
		if foundDevices != 1 || foundTraffic != 1 {
			t.Fatal("expected one device entry and one traffic entry")
		}
		want := strings.NewReplacer("{0}", "2", "{1}", tcase.max).Replace(tr("活跃 {0} 台 · 限额 {1}"))
		if !strings.Contains(pageText(a.devices()), want) {
			t.Errorf("device list must agree with profile: %q", want)
		}
	}
}
