package terminal

import (
	"encoding/json"
	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/client"
	"fmt"
	"regexp"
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
	if op != "lineCheck" && op != "toolStatus" {
		return ""
	}
	switch {
	case stage == "conclusion" || stage == "download":
		return ""
	case stage == "account" || stage == "devices" || stage == "plan" || stage == "network":
		return "账户与授权"
	case stage == "interface" || stage == "vpn":
		return "连接状态"
	case stage == "dns" || stage == "ipv4" || stage == "ipv6":
		return "DNS 与 IP"
	case strings.HasPrefix(stage, "http-"):
		return "HTTP"
	case strings.HasPrefix(stage, "https-"):
		return "HTTPS"
	case strings.HasPrefix(stage, "vpn-"):
		return "VPN 出口"
	case stage == "gateway":
		return "业务接口"
	default:
		return "FCP"
	}
}

func finishReport(op string, report map[string]any) {
	rows, _ := report["items"].([]client.Result)
	var lines strings.Builder
	fmt.Fprintf(&lines, "FastCat · %s · %s\n", op, time.Now().UTC().Format(time.RFC3339))
	if region, ok := report["exitRegion"].(string); ok && regionCode.MatchString(region) {
		fmt.Fprintln(&lines, "Exit", region)
	}
	var passed, warning, failed, skipped int
	for i, row := range rows {
		rows[i].Section = reportSection(op, row.Stage)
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
