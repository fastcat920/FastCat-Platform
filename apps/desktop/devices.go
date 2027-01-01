package main

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"fastcat.local/platform/api"
)

func deviceName(d api.Device) string {
	name := strings.TrimSpace(d.Name)
	if d.Platform == "ios" && (name == "" || strings.EqualFold(name, "ios")) {
		return tr("苹果移动设备")
	}
	if name == "" {
		return tr("未知设备")
	}
	return name
}
func deviceRemoved(d api.Device) bool {
	return d.State == "removed" || d.SessionState == "expired" || d.SessionState == "signed_out"
}
func deviceOnline(d api.Device) bool { return d.State == "online" || d.VPNState == "online" }
func lastContact(d api.Device) int64 {
	if d.LastOnline > 0 {
		return d.LastOnline
	}
	return d.LastSeen
}

func (a *app) deviceLists() (active, removed []api.Device) {
	removed = slices.Clone(a.overview.RemovedDevices)
	for _, d := range a.overview.Devices {
		if deviceRemoved(d) {
			removed = append(removed, d)
		} else {
			active = append(active, d)
		}
	}
	slices.SortStableFunc(active, func(a, b api.Device) int {
		if a.Current != b.Current {
			if a.Current {
				return -1
			}
			return 1
		}
		if deviceOnline(a) != deviceOnline(b) {
			if deviceOnline(a) {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(lastContact(b), lastContact(a)), strings.Compare(a.ID, b.ID))
	})
	slices.SortStableFunc(removed, func(a, b api.Device) int { return cmp.Compare(b.RemovedAt, a.RemovedAt) })
	return
}

func (a *app) devices() page {
	p := a.servicePage(tr(fcDevices), "profile")
	p.recordRefresh("devices")
	active, removed := a.deviceLists()
	limit := tr("无限制")
	if a.overview.Account.Devices > 0 {
		limit = fmt.Sprint(a.overview.Account.Devices)
	}
	count := strings.NewReplacer("{0}", fmt.Sprint(len(active)), "{1}", limit).Replace(tr("活跃 {0} 台 · 限额 {1}"))
	p.record("", recordRow(12,
		recordIcon("devices_outlined", 24, "accent").padded(10, 10).background("accent", 12),
		recordColumn(4, recordText(serviceText("当前设备"), 16, 600, ""), recordText(count, 12, 400, ""), recordText(tr("离线超过30天的设备会被自动移除"), 12, 400, "muted")).flex()))
	p.recordGroup(0, 16, 0)
	if len(active) == 0 && len(removed) == 0 {
		p.emptyRecords("devices_other_outlined", tr("暂无设备记录"), tr("登录过的设备会显示在这里，方便你随时移除。"))
	}
	for _, d := range active {
		p.deviceRecord(d, false)
	}
	if len(removed) > 0 {
		start := len(p.rows)
		icon := yn(a.historyExpanded, "expand", "chevron_right")
		p.record("devices-history", recordRow(8, recordColumn(4, recordRow(8, recordIcon("history_outlined", 20, "muted"),
			recordText(tr("历史设备"), 16, 600, ""), recordText(fmt.Sprint(len(removed)), 12, 400, "").padded(8, 3).background("muted", 14)).atLeast(0, 28),
			recordText(tr("仅保留 90 天内的移除记录，超期设备将自动清理"), 12, 400, "muted")).flex(), recordIcon(icon, 24, "muted")))
		p.recordGroup(start, 16, 0)
		if a.historyExpanded {
			for _, d := range removed {
				p.deviceRecord(d, true)
			}
		}
	}
	return p
}

func (p *page) deviceRecord(d api.Device, removed bool) {
	start := len(p.rows)
	status, tone := tr("离线占用"), "warning"
	switch {
	case removed && (d.SessionState == "expired" || d.RemovedBy == "expired"):
		status, tone = tr("已过期"), "accent"
	case removed:
		status, tone = tr("已移除"), "failure"
	case deviceOnline(d):
		status, tone = tr("在线"), "success"
	}
	head := recordRow(8, recordText(deviceName(d), 16, 600, "").flex(), recordPill(status, tone, 4))
	if !removed && d.ID != "" {
		p.recordWithAction(head, strings.ReplaceAll(tr("移除 {0}"), "{0}", deviceName(d)), "delete_outline", "failure", "remove:"+d.ID)
	} else {
		p.record("", head)
	}
	platform := map[string]string{"macos": "macOS", "windows": "Windows", "linux": "Linux", "ios": "iOS", "tvos": "tvOS", "android": "Android"}[d.Platform]
	if platform == "" {
		platform = yn(d.Platform != "", d.Platform, tr("未知"))
	}
	version := d.Version
	if version == "" {
		version = tr("未知版本")
	} else if d.Build > 0 {
		version += fmt.Sprintf(" (%d)", d.Build)
	}
	chip := func(key, label string) recordPart {
		return recordRow(6, recordIcon(key, 14, "muted"), recordText(label, 12, 400, "")).padded(10, 6).background("muted", 10)
	}
	p.record("", recordRow(8, chip("phone_android_outlined", platform), chip("monitor_heart_outlined", version)).padded(0, 3))
	p.record("", recordRow(0, chip("schedule_outlined", tr("最后在线")+" "+serviceTime(lastContact(d)))).padded(0, 2))
	info := func(title, value string) {
		if strings.TrimSpace(value) != "" {
			p.record("", recordText(title+": "+value, 12, 400, "muted"))
		}
	}
	info(tr("设备标识"), d.ID)
	info(tr("系统版本"), d.OSVersion)
	var network []string
	for _, v := range []string{localized(d.Location, d.LocationEN), localized(d.ISP, d.ISPEN)} {
		if v != "" {
			network = append(network, v)
		}
	}
	info(tr("归属地"), strings.Join(network, " · "))
	if d.RemovedAt > 0 {
		info(serviceText("移除时间"), serviceTime(d.RemovedAt))
	}
	info(tr("移除来源"), map[string]string{"idle": tr("自动移除"), "expired": tr("登录过期"), "logout": tr("退出登录"), "member": tr("用户移除"), "admin": tr("管理员移除"), "account": tr("账号变更")}[d.RemovedBy])
	if d.Current {
		p.record("", recordText(serviceText("当前设备"), 12, 600, "accent").padded(0, 2))
	}
	p.recordGroup(start, 14, 4)
}

func deviceCountText(count, limit int) string {
	if limit == 0 {
		return fmt.Sprintf("%d / %s", count, tr("不限设备"))
	}
	return fmt.Sprintf("%d / %d", count, limit)
}
