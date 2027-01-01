package terminal

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/uplink"
	"fastcat.local/platform/network/packet"
	"fastcat.local/platform/network/split"
	"fastcat.local/platform/sdk/client"
	"golang.org/x/net/idna"
	"golang.org/x/sync/singleflight"
)

// Per signed-in device. New flows observe the current immutable policy.
type toolSettings struct {
	MediaFull   bool       `json:"mediaFull,omitempty"`
	Transport   string     `json:"transport,omitempty"`
	Mode        string     `json:"mode,omitempty"`
	Media       []string   `json:"media,omitempty"`
	Auto        bool       `json:"auto"`
	NoIPv6      bool       `json:"noIPv6"`
	NoAAAA      bool       `json:"noAAAA"`
	DNSMode     string     `json:"dnsMode,omitempty"`
	ProxyDNS    string     `json:"proxyDNS,omitempty"`
	DNSDisabled bool       `json:"dnsDisabled,omitempty"`
	Fallback    string     `json:"fallback,omitempty"`
	Bootstrap   string     `json:"bootstrap,omitempty"`
	DNS         string     `json:"dns"`
	Rules       []toolRule `json:"rules"`
}
type toolRule struct {
	Host   string `json:"host"`
	Direct bool   `json:"direct"`
}

func destination(s string) string {
	s = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(s), "."))
	if ip, e := netip.ParseAddr(s); e == nil && ip.Zone() == "" {
		return ip.Unmap().String()
	}
	if p, e := netip.ParsePrefix(s); e == nil && !p.Addr().Is4In6() {
		return p.Masked().String()
	}
	domain, e := idna.Lookup.ToASCII(s)
	if e != nil || !api.CheckTargets([]api.DiagnosticTarget{{Name: "rule", Host: domain, Path: "/"}}) {
		return ""
	}
	return domain
}
func (r toolRule) matches(host string) bool {
	if ip, e := netip.ParseAddr(host); e == nil {
		if p, e := netip.ParsePrefix(r.Host); e == nil {
			return p.Contains(ip.Unmap())
		}
		return ip.Unmap().String() == r.Host
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	return host == r.Host || strings.HasSuffix(host, "."+r.Host)
}

func ruleDestination(raw string) string {
	x := strings.TrimSpace(raw)
	if strings.HasPrefix(x, "+.") {
		x = destination(x[2:])
		if net.ParseIP(x) != nil || strings.Contains(x, "/") {
			return ""
		}
		return x
	}
	return destination(x)
}

func (m *Engine) checkRule(body json.RawMessage) (any, error) {
	var in struct {
		Action, Host, Previous string
		Index                  int
	}
	if json.Unmarshal(body, &in) != nil {
		return nil, invalid
	}
	rows := m.sess.Tools.Rules
	edit := in.Action == "edit"
	if edit && (in.Index < 0 || in.Index >= len(rows) || rows[in.Index].Host != in.Previous) {
		return nil, invalid
	}
	h := ruleDestination(in.Host)
	if h == "" {
		return map[string]any{"reason": "请输入有效的域名、IP 或 CIDR"}, nil
	}
	for i, r := range rows {
		if (!edit || in.Index != i) && r.Host == h {
			return map[string]any{"reason": "与已有规则重复", "index": i + 1}, nil
		}
	}
	if !edit && len(rows) >= 64 {
		return map[string]any{"reason": "最多添加 64 条规则"}, nil
	}
	return map[string]bool{"ok": true}, nil
}
func (m *Engine) rulesHint() string {
	mode := m.sess.Tools.Mode
	r := m.networkCache.routing
	if l := m.policy; l != nil {
		l.mu.Lock()
		defer l.mu.Unlock()
		r = l.remote
	}
	if r != nil {
		if r.DisableCustom {
			return "面板已停用自定义分流，规则仅保存在本机"
		}
		if mode == "" {
			mode = r.Default
		}
	}
	if mode == "global" {
		return "全局模式下自定义规则不生效，切换至规则模式后启用"
	}
	return "按顺序首次匹配，未匹配时继续使用面板和内置规则。直连不经过 VPN。"
}
func (m *Engine) changeTools(b json.RawMessage) (any, error) {
	var x struct {
		Action, Transport, Mode, Host, Previous, DNS, Fallback, Bootstrap, DNSMode, ProxyDNS string
		Index                                                                                int
		Auto, Direct, NoIPv6, NoAAAA, DNSDisabled                                            bool
	}
	if json.Unmarshal(b, &x) != nil {
		return nil, invalid
	}
	t := m.sess.Tools
	t.Rules = slices.Clone(t.Rules)
	i := x.Index
	switch x.Action {
	case "transport":
		if m.active != nil || m.options.SystemTunnel {
			return nil, invalid
		}
		p := m.options.Target.Platform
		if p != "macos" && p != "windows" && p != "linux" {
			return nil, invalid
		}
		switch x.Transport {
		case "tun", "proxy", "system":
		case "adapter":
			if p == "macos" {
				return nil, invalid
			}
		default:
			return nil, invalid
		}
		t.Transport = x.Transport
	case "mode":
		if x.Mode != "rule" && x.Mode != "global" {
			return nil, invalid
		}
		t.Mode = x.Mode
	case "auto":
		t.Auto = x.Auto
	case "dns":
		t.DNS, t.Bootstrap, t.Fallback, t.ProxyDNS = x.DNS, x.Bootstrap, x.Fallback, x.ProxyDNS
		t.NoIPv6, t.NoAAAA, t.DNSDisabled, t.DNSMode = x.NoIPv6, x.NoAAAA, x.DNSDisabled, x.DNSMode
		if err := t.normalizeDNS(); err != nil {
			return nil, err
		}
	case "add", "edit":
		edit := x.Action == "edit"
		if edit && (i < 0 || i >= len(t.Rules) || t.Rules[i].Host != x.Previous) {
			return nil, invalid
		}
		h := ruleDestination(x.Host)
		if h == "" || !edit && len(t.Rules) >= 64 {
			return nil, invalid
		}
		for j, r := range t.Rules {
			if (!edit || i != j) && r.Host == h {
				return nil, invalid
			}
		}
		if edit {
			t.Rules[i] = toolRule{h, x.Direct}
		} else {
			t.Rules = append(t.Rules, toolRule{h, x.Direct})
		}
	case "remove", "up", "down", "flip":
		if i < 0 || i >= len(t.Rules) || x.Host != t.Rules[i].Host {
			return nil, invalid
		}
		switch x.Action {
		case "remove":
			t.Rules = append(t.Rules[:i], t.Rules[i+1:]...)
		case "up":
			if i == 0 {
				return nil, invalid
			}
			t.Rules[i-1], t.Rules[i] = t.Rules[i], t.Rules[i-1]
		case "down":
			if i+1 >= len(t.Rules) {
				return nil, invalid
			}
			t.Rules[i+1], t.Rules[i] = t.Rules[i], t.Rules[i+1]
		case "flip":
			t.Rules[i].Direct = !t.Rules[i].Direct
		}
	default:
		return nil, invalid
	}
	old := m.sess.Tools
	m.previousTools = &old
	return m.installTools(t), nil
}
func (m *Engine) installTools(t toolSettings) toolSettings {
	if !m.sess.Tools.sameDNS(t) {
		m.cancelLatency()
		m.c.EntryDNS = t.entryLookup()
		if m.active != nil {
			m.active.SetEntryDNS(m.c.EntryDNS)
		}
	}
	m.applyTools(t)
	m.reports = nil
	m.lastMedia = mediaHistory{}
	m.sess.Tools = t
	if m.profiles != nil && m.sess.Session.Device != "" {
		m.profiles[m.sess.toolKey()] = t
	}
	return t
}

// Never downgrade a failed proxy flow to direct. DNS overrides travel over
// the same authenticated link. With no override the exit retains the name
// for domain-based egress policy.
func (t toolSettings) dial(live *client.Connection) packet.Dial {
	return t.snapshot(live, nil, split.Config{})
}
func (t toolSettings) snapshot(live *client.Connection, group *directGroup, cfg split.Config) packet.Dial {
	return t.snapshotWithRules(live, group, cfg, nil)
}
func (t toolSettings) snapshotWithRules(live *client.Connection, group *directGroup, cfg split.Config, cache *client.RuleCache) packet.Dial {
	direct := t.routeMatcher(cfg, cache.Library)
	var pending singleflight.Group
	return func(ctx context.Context, network, target string) (packet.Pipe, error) {
		host, port, err := net.SplitHostPort(target)
		if err != nil {
			return nil, err
		}
		ip, parseErr := netip.ParseAddr(host)
		if t.NoIPv6 && ip.Is6() {
			return nil, invalid
		}
		domain, resolved := packet.ResolvedDomain(ctx)
		if (!resolved || domain != "") && direct(host, domain) {
			if t.NoIPv6 {
				network += "4"
			}
			d := uplink.Dialer(10 * time.Second)
			return group.dial(ctx, &d, network, target)
		}
		if parseErr != nil && t.DNS != "" && !t.DNSDisabled {
			addr, e := sharedLookup(ctx, &pending, host, func() (string, error) { return t.lookup(ctx, live, host) })
			if e != nil {
				return nil, e
			}
			target = net.JoinHostPort(addr, port)
		}
		s, e := live.Open(ctx, network, target)
		if e != nil {
			return nil, e
		}
		return packet.Stream{TrackedStream: s}, nil
	}
}

// The client can select only services authorized by the current network.
func selectedChecks(all []api.DiagnosticTarget, names []string) ([]api.DiagnosticTarget, error) {
	if names == nil {
		return all, nil
	}
	if len(names) == 0 || len(names) > len(all) {
		return nil, invalid
	}
	wanted := map[string]bool{}
	for _, name := range names {
		wanted[name] = true
	}
	var out []api.DiagnosticTarget
	for _, d := range all {
		if wanted[d.Name] {
			out = append(out, d)
		}
	}
	if len(out) != len(names) {
		return nil, invalid
	}
	return out, nil
}

// Only retain a recent report for the same session, panel and routing
// choice. It is explicitly labelled history and never replaces a new probe.
type mediaHistory struct {
	at                                               time.Time
	base, version, line, group, region, actual, path string
	checks                                           []api.DiagnosticTarget
	results                                          []client.Result
}

// Use the same decision as checkLink. A native VPN extension may own the
// tunnel in a separate process. A check against that same node still uses
// a temporary connection here, even when the system reports VPN connected.
func (m *Engine) diagnosticPath(actual string, local bool) string {
	if m.active != nil {
		if local {
			return "本机与当前隧道"
		}
		return "当前隧道"
	}
	if actual != "" {
		if local {
			return "本机与临时连接（当前节点）"
		}
		return "临时连接（当前节点）"
	}
	if local {
		return "本机与临时连接"
	}
	return "临时连接"
}

func (m *Engine) toolCheck(ctx context.Context, op string, body json.RawMessage) (data any, err error) {
	path := "节点探测"
	defer func() {
		if ctx.Err() != nil {
			data = nil
			err = ctx.Err()
			return
		}
		if report, ok := data.(map[string]any); ok && op != "mediaList" {
			if rows, ok := report["items"].([]client.Result); ok && len(rows) > 0 {
				report["probePath"] = path
			}
			finishReport(op, report)
			m.rememberCheck(op, body, report)
		}
	}()
	if op == "lineCheck" {
		var req networkInput
		if json.Unmarshal(body, &req) != nil {
			return nil, invalid
		}
		if req.Full {
			path = m.diagnosticPath(req.Actual, !req.Speed)
			return m.networkReport(ctx, req)
		}
	}
	m.step("account", 0, 2)
	if op == "toolStatus" {
		path = "账户与连接状态"
		return m.serviceStatus(ctx, body)
	}
	n, e := m.c.Network(ctx)
	if e != nil {
		return nil, e
	}
	if op == "mediaCheck" || op == "mediaList" {
		if !api.CheckTargets(n.Checks) {
			return nil, invalid
		}
		if m.options.TestTarget == "" {
			n.Checks = mediaCatalog(n.Checks)
		}
		if len(n.Checks) == 0 {
			return map[string]any{"configured": false}, nil
		}
		var x struct {
			Services []string
			Actual   string
			Remember bool
		}
		if json.Unmarshal(body, &x) != nil {
			return nil, invalid
		}
		if m.active != nil {
			x.Actual, _ = m.active.LiveIdentity()
		}
		if op == "mediaList" {
			names := []string{}
			for _, d := range n.Checks {
				names = append(names, d.Name)
			}
			m.mediaNames = names
			list := m.mediaOptions(names)
			old := m.lastMedia
			if time.Since(old.at) < 10*time.Minute && old.actual == x.Actual && old.base == m.c.Base && old.version == n.Version && old.line == m.sess.PreferredLine && old.group == m.sess.PreferredGroup && slices.Equal(old.checks, n.Checks) {
				list["recent"] = serviceResults("mediaCheck", old.results)
				if len(m.sess.Tools.Media) == 0 || m.sess.Tools.MediaFull {
					if len(old.results) != len(names) {
						delete(list, "recent")
					}
				} else if len(old.results) != len(m.sess.Tools.Media) || slices.ContainsFunc(old.results, func(row client.Result) bool { return !slices.Contains(m.sess.Tools.Media, row.Service) }) {
					delete(list, "recent")
				}
				list["exitRegion"] = old.region
				list["checkedAt"] = old.at.Unix()
				list["probePath"] = old.path
				if list["recent"] != nil {
					prev := map[string]any{"items": old.results, "exitRegion": old.region, "probePath": old.path}
					finishReportAt("mediaCheck", prev, old.at)
					list["snapshot"] = prev
				}
			} else {
				m.lastMedia = mediaHistory{}
			}
			return list, nil
		}
		all := n.Checks
		n.Checks, e = selectedChecks(n.Checks, x.Services)
		if e != nil {
			return nil, e
		}
		if x.Remember {
			m.sess.Tools.MediaFull = len(x.Services) == len(all)
			if !m.sess.Tools.MediaFull {
				m.sess.Tools.Media = slices.Clone(x.Services)
			}
			if m.profiles != nil && m.sess.Session.Device != "" {
				m.profiles[m.sess.toolKey()] = m.sess.Tools
			}
		}
		path = m.diagnosticPath(x.Actual, false)
		results, region := m.checkServices(ctx, n, x.Actual)
		if len(results) == 0 {
			return nil, invalid
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		m.lastMedia = mediaHistory{actual: x.Actual, path: path, at: time.Now(), base: m.c.Base, version: n.Version, line: m.sess.PreferredLine, group: m.sess.PreferredGroup, checks: all, results: slices.Clone(results), region: region}
		if slices.ContainsFunc(results, func(r client.Result) bool { return r.Line != "" && x.Actual != "" && x.Actual != r.Line }) {
			m.lastMedia = mediaHistory{}
		}
		return map[string]any{"configured": true, "items": results, "exitRegion": region}, nil
	}
	m.step("handshake", 1, 2)
	roots, e := m.roots(n)
	if e != nil {
		return nil, e
	}
	s, e := m.c.Choose(ctx, n.Lines, roots, "", 5*time.Second)
	if s == nil {
		return nil, e
	}
	defer s.Close()
	names := map[string]string{}
	for _, l := range n.Lines {
		names[l.ID] = l.Name
	}
	for i := range s.Results {
		s.Results[i].Service = names[s.Results[i].Line]
	}
	return map[string]any{"configured": true, "items": s.Results}, nil
}

// Keep only whitelisted operation names, outcome and time, never RPC bodies,
// account identifiers, destinations, tokens or raw errors. Guarded by Engine.mu.
type toolEvent struct {
	Count  int    `json:"count"`
	Code   string `json:"code,omitempty"`
	At     string `json:"at"`
	Action string `json:"action"`
	OK     bool   `json:"ok"`
}

func (m *Engine) noteTool(op string, data any, err error) {
	if m.logPaused || m.options.Desk || m.c.Token == "" {
		return
	}
	switch op {
	case "syncTools", "toolUndo", "networkSync", "connect", "disconnect", "select", "lineCheck", "mediaCheck", "toolChange", "toolStatus", "network", "remote":
	case "health":
		if err == nil {
			return
		}
	default:
		return
	}
	if report, ok := data.(map[string]any); ok && op == "lineCheck" {
		if rows, _ := report["items"].([]client.Result); len(rows) == 1 && rows[0].Stage == "download" {
			op = "speed"
		}
	}
	code := ""
	if err != nil {
		code = "unavailable"
		var ae api.Error
		switch {
		case errors.Is(err, context.Canceled):
			code = "cancelled"
		case errors.Is(err, context.DeadlineExceeded):
			code = "timeout"
		case errors.Is(err, client.ErrUnavailable):
			code = "no_line"
		case errors.As(err, &ae):
			switch ae.Code {
			case "invalid_input", "adapter_unavailable", "proxy_conflict", "forbidden", "no_line", "timeout", "expired", "no_authorized_line":
				code = ae.Code
			}
		}
	} else if report, ok := data.(map[string]any); ok && report["failed"] != nil {
		if n, _ := report["failed"].(int); n > 0 {
			code = "check_failed"
		} else if n, _ := report["warning"].(int); n > 0 {
			code = "warning"
		}
	}
	now := time.Now().Format("2006-01-02 15:04:05")
	if n := len(m.toolEvents); n > 0 {
		last := &m.toolEvents[n-1]
		if last.Action == op && last.Code == code && last.At == now {
			last.Count++
			return
		}
	}
	if len(m.toolEvents) >= 300 {
		m.logDropped += m.toolEvents[0].Count
		m.toolEvents = m.toolEvents[1:]
	}
	m.toolEvents = append(m.toolEvents, toolEvent{At: now, Action: op, OK: code == "" || code == "warning", Code: code, Count: 1})
}

func (t toolSettings) matcher(cfg split.Config) func(string) bool {
	return t.dynamicMatcher(cfg, func() *split.Library { return nil })
}
func (t toolSettings) dynamicMatcher(cfg split.Config, load func() *split.Library) func(string) bool {
	route := t.routeMatcher(cfg, load)
	return func(host string) bool { return route(host, "") }
}
func (t toolSettings) routeMatcher(cfg split.Config, load func() *split.Library) func(string, string) bool {
	if t.Mode != "" && t.Mode != "rule" {
		return func(string, string) bool { return false }
	}
	rules := make([]split.Rule, 0, len(t.Rules)+len(cfg.Rules))
	for _, r := range t.Rules {
		rules = append(rules, split.Rule(r))
	}
	cfg.Rules = append(rules, cfg.Rules...)
	// Resolve the current immutable index only when a flow opens.
	type binding struct {
		lib *split.Library
		p   *split.Policy
	}
	var active atomic.Pointer[binding]
	return func(h, domain string) bool {
		lib := load()
		v := active.Load()
		if v == nil || v.lib != lib {
			v = &binding{lib, split.NewWithLibrary(cfg, lib)}
			active.Store(v)
		}
		if domain != "" {
			return v.p.DirectResolved(domain, h)
		}
		return v.p.Direct(h)
	}
}

// Scope to one immutable routing snapshot and never cache past completion.
// An expired leader must not cancel other flows with longer deadlines.
func sharedLookup(ctx context.Context, g *singleflight.Group, host string, lookup func() (string, error)) (string, error) {
	key := strings.ToLower(strings.TrimSuffix(host, "."))
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		ch := g.DoChan(key, func() (any, error) { return lookup() })
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case r := <-ch:
			if r.Shared && (errors.Is(r.Err, context.Canceled) || errors.Is(r.Err, context.DeadlineExceeded)) && ctx.Err() == nil {
				return lookup()
			}
			if r.Err != nil {
				return "", r.Err
			}
			return r.Val.(string), nil
		}
	}
}
