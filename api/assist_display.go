package api

import (
	"fmt"
	"strings"
)

type assistLabel [2]string

var assistLabels = map[string]assistLabel{
	"basic": {"基础诊断", "Basic check"}, "deep": {"深入诊断", "Detailed check"},
	"reset_selection": {"恢复自动选线", "Restore automatic selection"},
	"refresh_routes":  {"刷新线路列表", "Refresh servers"},
	"pending":         {"等待确认", "Awaiting consent"}, "later": {"稍后处理", "Deferred"},
	"granted": {"已授权", "Allowed"}, "declined": {"已拒绝", "Declined"},
	"revoked": {"已撤销", "Revoked"}, "expired": {"已过期", "Expired"},
	"used": {"授权已用完", "Approval used"}, "cancelled": {"已停止", "Stopped"},
	"queued": {"等待设备", "Waiting for device"}, "running": {"执行中", "Running"},
	"done": {"已完成", "Completed"}, "failed": {"失败", "Failed"}, "timeout": {"超时", "Timed out"},
	"unconfirmed": {"结果未确认", "Unconfirmed"}, "rolled_back": {"已回滚", "Rolled back"},
	"config": {"配置有效性", "Configuration"}, "api": {"业务接口", "Account API"},
	"plan": {"套餐状态", "Plan"}, "network": {"线路接口", "Server list"},
	"selection": {"线路选择", "Selection"}, "vpn": {"VPN 状态", "VPN state"},
	"dns": {"面板域名解析", "Panel DNS"}, "handshake": {"FCP 握手", "FCP handshake"},
	"ok": {"正常", "OK"}, "unknown": {"未测得", "Unknown"}, "blocked": {"受限", "Restricted"},
	"entitlement": {"线路权限", "Server access"}, "availability": {"可用线路", "Server availability"}, "session": {"设备会话", "Device session"},
	"snapshot": {"线路版本", "Server list version"}, "front": {"入口", "Entry"}, "tunnel": {"中继", "Relay"}, "exit": {"落地服务", "Exit service"}, "outlet": {"路由出口", "Outbound route"},
	"agent": {"节点服务", "Node service"}, "partial": {"部分异常", "Partially degraded"},
	"no_line": {"没有线路", "No server"}, "unavailable": {"不可用", "Unavailable"}, "invalid_input": {"参数无效", "Invalid input"},
	"adapter_unavailable": {"网络适配器不可用", "Network adapter unavailable"}, "proxy_conflict": {"代理冲突", "Proxy conflict"},
	"forbidden": {"未获许可", "Access denied"}, "no_authorized_line": {"未授权线路", "No authorized server"},
	"check_failed": {"检测失败", "Check failed"}, "warning": {"需检查", "Needs review"},
	"offline": {"离线", "Offline"}, "system": {"系统", "System"}, "device": {"设备", "Device"},
	"member": {"用户", "Member"}, "staff": {"客服", "Agent"}, "ai": {"智能客服", "AI"},
	"connect": {"连接", "Connect"}, "disconnect": {"断开", "Disconnect"}, "networkSync": {"同步线路", "Sync servers"},
	"select": {"选择线路", "Select server"}, "lineCheck": {"检查线路", "Check server"}, "toolStatus": {"服务检查", "Service check"},
	"remote": {"配置同步", "Configuration sync"}, "health": {"连接状态", "Health"}, "syncTools": {"同步设置", "Sync preferences"},
}

func assistText(code string, en int) string {
	if l, ok := assistLabels[code]; ok {
		return l[en]
	}
	return code // Closed protocol vocabulary, never free-form client input.
}
func assistTitle(scope, op, state string, en int) string {
	if op != "" {
		scope = op
	}
	return assistText(scope, en) + " · " + assistText(state, en)
}
func (g AssistGrant) explanation(en int) string {
	minutes := 15
	if g.Actor == "ai" && g.Scope == "basic" {
		minutes = 30
	}
	if g.Operation == "reset_selection" {
		return assistLabel{"仅本次清除已失效的手动选择，下次连接改用自动选线。不会更改当前 VPN 连接或系统设置。请在 2 分钟内完成操作。", "Clear an unavailable selection once and use automatic selection next time. No change to your current VPN connection or system settings. Complete within 2 minutes."}[en]
	}
	if g.Operation == "refresh_routes" {
		return assistLabel{"仅本次刷新此设备的线路列表，保留当前线路选择。不会主动断开连接。请在 2 分钟内完成操作。", "Refresh this device’s server list once within 2 minutes. Keep your selection. The current connection will not be disconnected."}[en]
	}
	what := assistLabel{"查看套餐、应用和连接状态", "Check plan, app and connection status"}
	if g.Scope == "deep" {
		what = assistLabel{"核对套餐、连接、DNS、线路握手和对应的服务端状态，分享最近 30 分钟最多 20 条脱敏事件", "Check plan, connection, DNS, handshake and matching server health. Share up to 20 sanitized events from the last 30 minutes"}
	}
	return what[en] + fmt.Sprintf(assistLabel{"。仅限本设备，%d 分钟内有效，随时可撤销。智能客服与接手客服可查看本次报告，不含浏览记录或密码。", " on this device for %d minutes. Revoke at any time. AI and assigned agents can review the report. No passwords or browsing history."}[en], minutes)
}
func (r *AssistReport) detail(en int) string {
	if r == nil {
		return ""
	}
	var rows []string
	for _, c := range r.Checks {
		row := assistText(c.Code, en) + "  ·  " + assistText(c.State, en)
		if c.MS > 0 {
			row += fmt.Sprintf("  %d ms", c.MS)
		}
		rows = append(rows, row)
	}
	if len(r.Events) > 0 {
		rows = append(rows, assistLabel{"\n脱敏事件", "\nSanitized events"}[en])
	}
	for _, e := range r.Events {
		rows = append(rows, fmt.Sprintf(assistLabel{"%d 分钟前  %s · %s × %d", "%d min ago  %s · %s × %d"}[en], e.MinutesAgo, assistText(e.Action, en), assistText(e.Code, en), e.Count))
	}
	return strings.Join(rows, "\n")
}

// Keep descriptions consistent on all native platforms. No application
// consumes a localized label as an instruction or an authorization token.
func (s *AssistState) Describe() {
	for i := range s.Grants {
		g := &s.Grants[i]
		g.Title, g.TitleEN = assistTitle(g.Scope, g.Operation, g.State, 0), assistTitle(g.Scope, g.Operation, g.State, 1)
		g.Explanation, g.ExplanationEN = g.explanation(0), g.explanation(1)
	}
	for i := range s.Tasks {
		j := &s.Tasks[i]
		for _, g := range s.Grants {
			if j.Request == g.ID && len(g.Target) >= 6 {
				j.Source = g.Name + " · " + g.Target[:6]
				break
			}
		}
		j.Title, j.TitleEN = assistTitle(j.Scope, j.Operation, j.State, 0), assistTitle(j.Scope, j.Operation, j.State, 1)
		j.Detail, j.DetailEN = j.Report.detail(0), j.Report.detail(1)
		if j.Scope == "repair" {
			var note assistLabel
			switch j.State {
			case "done":
				note = assistLabel{"已核对最新线路列表和选择结果。实际连接仍需尝试。", "The latest server list and selection were verified. Try connecting to confirm."}
			case "failed":
				note = assistLabel{"未通过前置检查，未改动本机设置。", "Preflight failed. Local settings were unchanged."}
			case "rolled_back":
				note = assistLabel{"验证失败，已保留原线路列表和选择。", "Verification failed. The previous list and selection were kept."}
			case "unconfirmed":
				note = assistLabel{"未收到最终回执。请在本机核实，不会自动重试。", "No final receipt. Check this device. There is no automatic retry."}
			}
			j.Detail, j.DetailEN = note[0], note[1]
		}
		if f := j.Finding; f != nil {
			j.Detail = strings.TrimSpace(f.Summary + "\n\n" + j.Detail)
			j.DetailEN = strings.TrimSpace(f.SummaryEN + "\n\n" + j.DetailEN)
			if len(f.Service) > 0 {
				service := AssistReport{Checks: f.Service}
				j.Detail += "\n\n服务端核对\n" + service.detail(0)
				j.DetailEN += "\n\nPanel checks\n" + service.detail(1)
			}
			if f.Guide != "" {
				j.Detail += "\n\n知识库 · " + f.Guide
				j.DetailEN += "\n\nGuide · " + f.Guide
			}
		}
	}
	for i := range s.Events {
		e := &s.Events[i]
		e.Title = assistText(e.By, 0) + " · " + assistTitle(e.Scope, e.Operation, e.Event, 0)
		e.TitleEN = assistText(e.By, 1) + " · " + assistTitle(e.Scope, e.Operation, e.Event, 1)
	}
}
