package main

import (
	"cmp"
	"fmt"
	"slices"
	"time"

	"fastcat.local/platform/api"
)

func deviceName(d api.Device) string {
	if d.Name == "" {
		return tr("未知设备")
	}
	return d.Name
}

func deviceRef(id string) string {
	return "#" + id[max(0, len(id)-8):]
}

func deviceInfo(d api.Device) string {
	platform := map[string]string{
		"ios": "iOS", "android": "Android", "macos": "macOS", "tvos": "tvOS", "linux": "Linux", "windows": "Windows",
	}[d.Platform]
	if platform == "" {
		platform = tr("未知平台")
	}
	if d.Version != "" {
		platform += " · FastCat " + d.Version
		if d.Build > 0 {
			platform += fmt.Sprintf(" (%d)", d.Build)
		}
	}
	status := tr("已登记")
	switch d.SessionState {
	case "active":
		status = tr("登录有效")
	case "expired":
		status = tr("登录已过期")
	case "signed_out":
		status = tr("未登录")
	}
	return platform + "    ·    " + status
}

func (a *app) devices() page {
	p := a.frame(tr(fcDevices))
	devices := slices.Clone(a.overview.Devices)
	slices.SortStableFunc(devices, func(a, b api.Device) int {
		if a.Current != b.Current {
			if a.Current {
				return -1
			}
			return 1
		}
		if (a.SessionState == "active") != (b.SessionState == "active") {
			if a.SessionState == "active" {
				return -1
			}
			return 1
		}
		return cmp.Compare(b.LastSeen, a.LastSeen)
	})
	limit := a.overview.Account.Devices
	if limit > 0 {
		p.heading(fmt.Sprintf("%s    %d / %d", tr("设备名额"), len(devices), limit))
		p.add("progress", tr("设备名额"), "", fmt.Sprint(min(100, len(devices)*100/limit)))
	} else {
		p.heading(fmt.Sprintf("%s    %d", tr("设备名额"), len(devices)))
	}
	p.note(tr("退出登录仍占用名额，移除设备后释放。"))
	if len(devices) == 0 {
		p.note(tr("暂无已登记设备"))
	}
	for i, d := range devices {
		if i == 0 || devices[i-1].Current != d.Current {
			p.note(yn(d.Current, tr("本机"), tr("其他设备")))
		}
		p.add("heading", deviceName(d), "", "device-name")
		p.add("button", tr("移除"), "remove:"+d.ID, "device-remove")
		p.label(deviceInfo(d))
		seen := tr("暂无记录")
		if d.LastSeen > 0 {
			seen = time.Unix(d.LastSeen, 0).Format("2006/01/02 15:04")
		}
		p.note(tr("最近活跃") + "  " + seen + "    ·    " + deviceRef(d.ID))
	}
	p.button(tr("返回"), "profile")
	return p
}
