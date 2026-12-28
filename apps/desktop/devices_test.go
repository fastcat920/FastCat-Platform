package main

import (
	"fastcat.local/platform/api"
	"strings"
	"testing"
)

func TestDeviceList(t *testing.T) {
	a := &app{page: "devices"}
	a.overview.Account.Devices = 3
	a.overview.Devices = []api.Device{
		{ID: "0123456789", Name: "Old", LastSeen: 100, SessionState: "signed_out"},
		{ID: "aabbccdd", Name: "Mac", Platform: "macos", Build: 13, Version: "0.2.0", SessionState: "active"},
		{ID: "11", Name: "TV", Current: true},
	}
	var names, details []string
	p := a.devices()
	for i, r := range p.rows {
		if r.detail == "device-name" {
			if p.rows[i+1].detail != "device-remove" {
				t.Fatal("missing action")
			}
			names = append(names, r.text)
		}
		details = append(details, r.text)
	}
	if strings.Join(names, ",") != "TV,Mac,Old" || a.overview.Devices[0].Name != "Old" {
		t.Fatal(names)
	}
	for _, text := range []string{"3 / 3", "macOS · FastCat 0.2.0 (13)", tr("未登录"), "#23456789", tr("暂无记录")} {
		if !strings.Contains(strings.Join(details, " "), text) {
			t.Fatal(text, details)
		}
	}
}
