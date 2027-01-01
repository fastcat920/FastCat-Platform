package terminal

import (
	"encoding/json"
	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/client"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Device IDs are issued per account and public key. Never persist a login token here.
func (s saved) toolKey() string {
	return api.Hash([]byte(s.Base + "\x00" + s.Device + "\x00" + s.Session.Device))
}
func (m *Engine) SavedTools() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.options.Desk && m.c.Token != "" && m.sess.Session.Device != "" && (len(m.toolEvents) > 0 || m.logPaused) {
		if m.profiles == nil {
			m.profiles = make(map[string]toolSettings)
		}
		m.profiles[m.sess.toolKey()] = m.sess.Tools
	}
	if m.options.Desk || len(m.profiles) == 0 {
		return ""
	}
	profiles := make(map[string]savedProfile, len(m.profiles))
	for k, t := range m.profiles {
		profile := savedProfile{toolSettings: t}
		if m.c.Token != "" && m.sess.Session.Device != "" && k == m.sess.toolKey() {
			profile.Recent = m.toolEvents[max(0, len(m.toolEvents)-100):]
			profile.Paused = m.logPaused
		}
		profiles[k] = profile
	}
	b, _ := json.Marshal(profiles)
	return string(b)
}

// Keep operational history out of the tunnel configuration and the login
// session. Only the current device profile can restore it, never a new login.
type savedProfile struct {
	toolSettings
	Recent []toolEvent `json:"recent,omitempty"`
	Paused bool        `json:"paused,omitempty"`
}

func (m *Engine) restoreLogs(data string) {
	if m.c.Token == "" || m.options.Desk || m.sess.Session.Device == "" {
		return
	}
	var profiles map[string]savedProfile
	if json.Unmarshal([]byte(data), &profiles) != nil {
		return
	}
	profile := profiles[m.sess.toolKey()]
	m.logPaused = profile.Paused
	for _, e := range profile.Recent[max(0, len(profile.Recent)-100):] {
		if _, err := time.Parse("2006-01-02 15:04:05", e.At); err != nil || e.Count < 1 {
			continue
		}
		switch e.Action {
		case "syncTools", "toolUndo", "networkSync", "connect", "disconnect", "select", "lineCheck", "mediaCheck", "toolChange", "toolStatus", "network", "remote", "health", "speed":
		default:
			continue
		}
		switch e.Code {
		case "", "unavailable", "cancelled", "timeout", "no_line", "invalid_input", "adapter_unavailable", "proxy_conflict", "forbidden", "expired", "no_authorized_line", "check_failed", "warning":
		default:
			continue
		}
		m.toolEvents = append(m.toolEvents, e)
	}
}

type toolProgress struct {
	Stage       string
	Done, Total int
	Items       []client.Result
}

func (m *Engine) step(stage string, done, total int) {
	m.progress.Store(&toolProgress{Stage: stage, Done: done, Total: total})
}

func (m *Engine) partial(stage string, total int, rows []client.Result) {
	m.progress.Store(&toolProgress{Stage: stage, Done: len(rows), Total: total, Items: append([]client.Result(nil), rows...)})
}

var speedMetric = regexp.MustCompile(`^[0-9]{1,6}\.[0-9]{2} Mbps$`)

func reportSection(op, stage string) string {
	if op == "mediaCheck" {
		for i, target := range builtins {
			if stage == "media-"+target.Name {
				if i < 10 {
					return "流媒体"
				}
				return "AI 服务"
			}
		}
		return "面板检测项"
	}
	if op == "toolStatus" {
		switch stage {
		case "account", "plan", "devices", "network", "gateway":
			return "业务服务"
		default:
			return "代理与系统"
		}
	}
	if op != "lineCheck" {
		return ""
	}
	switch {
	case stage == "conclusion":
		return "诊断结论"
	case stage == "download":
		return "下载测速"
	case stage == "interface" || stage == "vpn":
		return "网络类型"
	case stage == "dns" || stage == "ipv4" || stage == "ipv6":
		return "DNS 与 IP 连通性"
	case strings.HasPrefix(stage, "http-"):
		return "本机 HTTP"
	case strings.HasPrefix(stage, "https-"):
		return "本机 HTTPS"
	case strings.HasPrefix(stage, "vpn-"):
		return "节点代理 HTTPS"
	default:
		return "节点分层检测"
	}
}

// All clients receive the same groups, order and labels during progress,
// after completion, and when returning to a recently viewed diagnostic.
func serviceResults(op string, rows []client.Result) []client.Result {
	out := slices.Clone(rows)
	for i := range out {
		row := &out[i]
		row.Section = reportSection(op, row.Stage)
		switch op {
		case "toolStatus":
			switch row.Stage {
			case "gateway":
				row.Service = "网关接口"
			case "plan":
				row.Service = "订阅状态"
			case "selection":
				row.Service = "当前节点"
			case "vpn":
				row.Service = "系统 VPN 隧道"
			case "dns":
				row.Service = "DNS"
			case "tunnel":
				row.Service = "代理内核"
			}
		case "lineCheck":
			switch row.Stage {
			case "vpn":
				row.Service = "VPN 状态"
			case "selection":
				row.Service = "节点入口"
			case "entryDNS":
				row.Service = "节点 DNS"
			case "dns":
				row.Service = "DNS 解析"
			case "transport":
				row.Service = "节点端口"
			}
		case "mediaCheck":
			// A failed handshake must still place each service in its own group.
			if row.Section == "面板检测项" {
				row.Section = reportSection(op, "media-"+row.Service)
			}
		}
	}
	var sections []string
	switch op {
	case "lineCheck":
		sections = []string{"诊断结论", "下载测速", "网络类型", "DNS 与 IP 连通性", "节点分层检测", "本机 HTTP", "本机 HTTPS", "节点代理 HTTPS"}
	case "toolStatus":
		sections = []string{"业务服务", "代理与系统"}
	case "mediaCheck":
		sections = []string{"流媒体", "AI 服务", "面板检测项"}
	}
	slices.SortStableFunc(out, func(a, b client.Result) int {
		if a.Section != b.Section {
			return slices.Index(sections, a.Section) - slices.Index(sections, b.Section)
		}
		if op == "mediaCheck" && a.Section != "面板检测项" {
			idx := func(r client.Result) int {
				return slices.IndexFunc(builtins, func(d api.DiagnosticTarget) bool { return d.Name == r.Service })
			}
			return idx(a) - idx(b)
		}
		return 0
	})
	return out
}
func (m *Engine) partialReport(op, stage string, total int, rows []client.Result) {
	m.partial(stage, total, serviceResults(op, rows))
}
func finishReport(op string, report map[string]any) {
	finishReportAt(op, report, time.Now())
}
func finishReportAt(op string, report map[string]any, at time.Time) {
	rows, _ := report["items"].([]client.Result)
	rows = serviceResults(op, rows)
	report["items"] = rows
	var lines strings.Builder
	now := at.UTC()
	report["checkedAt"] = now.Unix()
	fmt.Fprintf(&lines, "FastCat · %s · %s\n", op, now.Format(time.RFC3339))
	// Only fixed route descriptions are safe to include in a shared report.
	switch path, _ := report["probePath"].(string); path {
	case "节点探测", "账户与连接状态", "本机与当前隧道", "本机与临时连接", "本机与临时连接（当前节点）", "当前隧道", "临时连接", "临时连接（当前节点）":
		fmt.Fprintln(&lines, "Path", path)
	}
	if region, ok := report["exitRegion"].(string); ok && regionCode.MatchString(region) {
		fmt.Fprintln(&lines, "Exit", region)
	}
	var passed, warning, failed, skipped int
	for i, row := range rows {
		switch row.Status {
		case "ok":
			passed++
		case "warning", "restricted", "verification", "uncertain", "originalsOnly":
			warning++
		case "skipped":
			skipped++
		default:
			failed++
		}
		// Avoid user-defined line labels, hostnames, IPs, identities and raw errors.
		fmt.Fprintf(&lines, "#%d %s %s %dms", i+1, row.Stage, row.Status, row.Millis)
		if row.Stage == "download" && row.Status == "ok" && speedMetric.MatchString(row.Value) {
			fmt.Fprintf(&lines, " %s", row.Value)
		}
		if row.HTTP > 0 {
			fmt.Fprintf(&lines, " HTTP %d", row.HTTP)
		}
		if regionCode.MatchString(row.Region) {
			fmt.Fprintf(&lines, " %s", row.Region)
		}
		lines.WriteByte('\n')
	}
	report["passed"] = passed
	report["warning"] = warning
	report["failed"] = failed
	report["skipped"] = skipped
	report["report"] = strings.TrimSpace(lines.String())
}
