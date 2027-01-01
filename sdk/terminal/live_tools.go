package terminal

import (
	"context"
	"encoding/json"
	"fastcat.local/platform/api"
	"fastcat.local/platform/network/split"
	"fastcat.local/platform/sdk/client"
	"strings"
	"sync"
	"sync/atomic"

	"fastcat.local/platform/network/packet"
)

// Each connection owns its own dial snapshot. Old connections never use a
// later session's transport, even when shutdown overlaps a policy refresh.
type liveTools struct {
	rules    *client.RuleCache
	mu       sync.Mutex
	remote   *api.ClientRouting
	settings toolSettings
	active   *client.Connection
	stopped  bool
	dial     atomic.Pointer[packet.Dial]
	stack    *packet.Stack
	direct   *directGroup
}

func (l *liveTools) open(ctx context.Context, network, target string) (packet.Pipe, error) {
	return (*l.dial.Load())(ctx, network, target)
}
func (m *Engine) applyTools(t toolSettings) {
	if m.policy == nil || m.active == nil {
		return
	}
	l := m.policy
	l.mu.Lock()
	l.settings = t
	l.active = m.active
	l.rebuild()
	l.mu.Unlock()
	if p := m.policy.stack; p != nil {
		p.SetNoAAAA(t.NoAAAA || t.NoIPv6)
		if !m.sess.Tools.sameDNS(t) {
			p.SetResolver(t.realLookup(m.active))
		}
	}
}

// The extension reads only the local shared keychain. Reject stale sessions
// and revalidate input before changing any running policy.
func (m *Engine) syncTools(b json.RawMessage) (any, error) {
	var x struct {
		Device string
		Tools  *toolSettings
	}
	if json.Unmarshal(b, &x) != nil || x.Device == "" || x.Device != m.sess.Session.Device || m.active == nil || x.Tools == nil {
		return nil, invalid
	}
	t := *x.Tools
	if (t.Mode != "" && t.Mode != "rule" && t.Mode != "global") || len(t.Rules) > 64 || t.normalizeDNS() != nil {
		return nil, invalid
	}
	for _, r := range t.Rules {
		if r.Host == "" || destination(r.Host) != r.Host {
			return nil, invalid
		}
	}
	m.installTools(t)
	return map[string]bool{"ok": true}, nil
}
func checkResolvers(b json.RawMessage) (any, error) {
	var x struct {
		DNS, Fallback, Bootstrap, ProxyDNS, DNSMode string
		DNSDisabled                                 bool
		NoIPv6                                      bool
	}
	if json.Unmarshal(b, &x) != nil {
		return nil, invalid
	}
	if x.DNSMode != "" && x.DNSMode != "fake-ip" && x.DNSMode != "redir-host" {
		return nil, invalid
	}
	if strings.TrimSpace(x.DNS) == "" && (strings.TrimSpace(x.Fallback+x.Bootstrap+x.ProxyDNS) != "" || x.DNSMode != "" && !x.DNSDisabled) {
		return map[string]any{"field": "dns", "index": 1, "reason": "请填写主 DNS"}, nil
	}
	for i, raw := range []string{x.DNS, x.Fallback, x.Bootstrap, x.ProxyDNS} {
		if _, err := resolverList(raw, x.NoIPv6, i == 2); err == nil {
			continue
		}
		n := 0
		reason := "请检查地址格式和 IP 类型"
		for _, part := range strings.Split(strings.NewReplacer("\n", ",", "\r", ",").Replace(raw), ",") {
			if strings.TrimSpace(part) == "" {
				continue
			}
			n++
			if n > 4 {
				reason = "每组最多 4 个地址"
				break
			}
			if _, err := resolverList(part, x.NoIPv6, i == 2); err != nil {
				if _, err := resolverList(part, false, i == 2); err == nil && x.NoIPv6 {
					reason = "已禁用 IPv6，请使用 IPv4 地址"
				} else if i == 2 {
					reason = "引导 DNS 必须使用公网 IP"
				}
				break
			}
		}
		return map[string]any{"field": []string{"dns", "fallback", "bootstrap", "proxyDNS"}[i], "index": max(1, n), "reason": reason}, nil
	}
	return map[string]bool{"ok": true}, nil
}

func (l *liveTools) update(r *api.ClientRouting) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.stopped || l.remote == r || (l.remote != nil && r != nil && l.remote.Revision == r.Revision) {
		return
	}
	l.remote = r
	if l.active != nil {
		l.rebuild()
	}
}
func (l *liveTools) stop() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.stopped = true
	l.direct.stop()
}
func (l *liveTools) rebuild() {
	t := l.settings
	var cfg split.Config
	if r := l.remote; r != nil {
		cfg = r.Config
		if r.DisableCustom {
			t.Rules = nil
		}
		if t.Mode == "" {
			t.Mode = r.Default
		}
	}
	if t.Mode == "" {
		t.Mode = "rule"
	}
	old := l.direct
	if t.Mode == "rule" {
		if old == nil {
			l.direct = &directGroup{}
		}
	} else {
		l.direct = nil
	}
	d := t.snapshotWithRules(l.active, l.direct, cfg, l.rules)
	l.dial.Store(&d)
	if old != l.direct {
		old.stop()
	}
}

func (l *liveTools) effectiveMode(saved string) string {
	if saved != "" {
		return saved
	}
	if l != nil {
		l.mu.Lock()
		defer l.mu.Unlock()
		if l.remote != nil {
			return l.remote.Default
		}
	}
	return "rule"
}
