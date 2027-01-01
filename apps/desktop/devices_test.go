package main

import (
	"fastcat.local/platform/api"
	"strings"
	"testing"
)

func TestDeviceList(t *testing.T) {
	a := &app{page: "devices"}
	a.status.Logged = true
	a.overview.Account.Devices = 3
	a.overview.Devices = []api.Device{
		{ID: "0123456789", Name: "Old", LastSeen: 100, SessionState: "signed_out", RemovedBy: "idle", RemovedAt: 101},
		{ID: "aabbccdd", Name: "Mac", Platform: "macos", Build: 13, Version: "0.2.0", SessionState: "active"},
		{ID: "11", Name: "TV", Current: true, Platform: "tvos", OSVersion: "18.3", VPNState: "online", Location: "中国 · 上海", ISP: "中国移动", LocatedAt: 100},
	}
	p := a.devices()
	text := pageText(p)
	for _, value := range []string{tr("在线"), "18.3", "中国 · 上海", "中国移动", serviceText("当前设备"), tr("离线占用"), tr("历史设备"), "macOS", "0.2.0 (13)", "90", "30"} {
		if !strings.Contains(text, value) {
			t.Errorf("missing %s in %s", value, text)
		}
	}
	if strings.Contains(text, "0123456789") || strings.Index(text, "TV") > strings.Index(text, "Mac") || a.overview.Devices[0].Name != "Old" {
		t.Fatal("incorrect default order or history", text)
	}
	history, err := a.handle(event{action: "devices-history"})
	if err != nil || !strings.Contains(pageText(history), "0123456789") || !strings.Contains(pageText(history), tr("自动移除")) {
		t.Fatal(pageText(history), err)
	}
	var ids []string
	for _, r := range history.rows {
		if strings.HasPrefix(r.id, "remove:") {
			ids = append(ids, r.id)
		}
	}
	if strings.Join(ids, ",") != "remove:11,remove:aabbccdd" {
		t.Fatal(ids)
	}
	if _, err = a.handle(event{action: "remove:0123456789"}); err == nil || a.confirm != nil {
		t.Fatal("removed device must be read-only")
	}
	confirm, err := a.handle(event{action: "remove:11"})
	if err != nil || a.confirm == nil || a.confirm.op != "revoke" || !a.status.Logged || !strings.Contains(pageText(confirm), tr("这台设备是当前登录设备，移除后会立即退出登录。")) {
		t.Fatal("missing self-removal confirmation", err, pageText(confirm))
	}
}
