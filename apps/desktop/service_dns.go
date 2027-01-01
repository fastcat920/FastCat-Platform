package main

import (
	"errors"
	"strconv"
	"strings"
)

// Opening an editor and resetting it must not change the packet path. Only an
// explicit Apply installs a complete, validated snapshot in the running engine.
type dnsForm struct {
	DNS, ProxyDNS, Bootstrap, Fallback, DNSMode string
	DNSDisabled, NoIPv6, NoAAAA                 bool
}

type dnsEditor struct {
	saved, draft   dnsForm
	confirm, group string
}

func (d dnsForm) input() map[string]any {
	return map[string]any{"action": "dns", "dns": d.DNS, "proxyDNS": d.ProxyDNS, "bootstrap": d.Bootstrap, "fallback": d.Fallback,
		"dnsMode": d.DNSMode, "dnsDisabled": d.DNSDisabled, "noIPv6": d.NoIPv6, "noAAAA": d.NoAAAA}
}

type dnsGroup struct {
	key, title, hint string
	value            *string
}

func (d *dnsForm) groups() []dnsGroup {
	return []dnsGroup{
		{"dns", tr("域名服务器"), tr("用于解析域名"), &d.DNS},
		{"proxyDNS", tr("代理域名服务器"), tr("用于解析代理节点的域名"), &d.ProxyDNS},
		{"bootstrap", tr("默认域名服务器"), tr("用于解析DNS服务器"), &d.Bootstrap},
		{"fallback", "Fallback", tr("一般情况下使用境外DNS"), &d.Fallback},
	}
}

func (a *app) dnsPage() page {
	d := a.dns.draft
	p := a.servicePage(tr("DNS"), "tool:back")
	p.support = shortcut("tool:defaults", tr("重置"))
	p.recordSection(tr("选项"))
	start := len(p.rows)
	for i, t := range []struct {
		key, title, hint, icon string
		enabled                bool
	}{
		{"ipv6", tr("IPv6 流量"), tr("允许 VPN/TUN 接收并转发 IPv6 流量"), "public_outlined", !d.NoIPv6},
		{"override", tr("覆写DNS"), tr("开启后将覆盖配置中的DNS选项"), "layers_outlined", !d.DNSDisabled},
		{"aaaa", "DNS IPv6", tr("允许 DNS 返回 IPv6（AAAA）解析结果"), "language_outlined", !d.NoAAAA},
	} {
		if i != 0 {
			p.record("", recordPart{kind: "divider"})
		}
		r := p.record("tool:dnsToggle:"+t.key, recordRow(16, recordIcon(t.icon, 24, ""),
			recordColumn(4, recordText(t.title, 16, 400, ""), recordText(t.hint, 12, 400, "muted")).flex(),
			recordIcon(yn(t.enabled, "on", "off"), 40, yn(t.enabled, "accent", "muted")).atLeast(46, 28)).atLeast(0, 44))
		r.disabled = i == 2 && d.DNSDisabled
		r.text += " · " + yn(t.enabled, tr("已开启"), tr("已关闭"))
	}
	p.record("tool:dnsToggle:mode", recordRow(16, recordIcon("route_outlined", 24, ""), recordText(tr("DNS模式"), 16, 400, "").flex(),
		recordRow(6, recordText(d.DNSMode, 14, 500, "accent").noWrap(), recordIcon("expand", 16, "accent"))).atLeast(0, 44)).disabled = d.DNSDisabled
	p.recordGroup(start, 16, 10)
	p.recordSection(tr("服务器"))
	start = len(p.rows)
	for i, g := range d.groups() {
		if i != 0 {
			p.record("", recordPart{kind: "divider"})
		}
		values := strings.Split(*g.value, ",")
		preview := values[0]
		if preview == "" {
			preview = g.hint
		} else if len(values) > 1 {
			preview += "  (+" + strconv.Itoa(len(values)-1) + ")"
		}
		p.record("tool:dnsGroup:"+g.key, recordRow(16, recordIcon("storage_outlined", 24, ""),
			recordColumn(4, recordText(g.title, 16, 400, ""), recordText(preview, 12, 400, "muted")).flex(), recordIcon("chevron_right", 20, "muted")).padded(10, 8).atLeast(0, 56)).disabled = d.DNSDisabled
	}
	p.recordGroup(start, 6, 0)
	if d != a.dns.saved {
		p.primary(tr("设置待生效 · 立即应用"), "tool:applyDNS")
	}
	return p
}

func (a *app) checkDNS(d dnsForm) (string, error) {
	var check struct {
		OK            bool
		Reason, Field string
		Index         int
	}
	if err := a.call("checkResolvers", d.input(), &check); err != nil {
		return "", err
	}
	if check.OK {
		return "", nil
	}
	note := strings.ReplaceAll(tr("第 {0} 行地址无效。"), "{0}", strconv.Itoa(check.Index)) + " " + tr(check.Reason)
	for _, g := range d.groups() {
		if g.key == check.Field {
			return g.title + " · " + note, nil
		}
	}
	return note, nil
}

func (a *app) dnsAction(op, key string, f map[string]string) (page, error) {
	hold, bad := page{keep: true}, errors.New("invalid_input")
	d := &a.dns.draft
	if op != "dns" && d.DNSMode == "" {
		return hold, bad
	}
	switch op {
	case "dns", "confirmDNSReset":
		if op == "confirmDNSReset" && a.dns.confirm != "reset" {
			return hold, bad
		}
		var data dnsForm
		if err := a.call("dnsPreferences", map[string]bool{"defaults": op != "dns"}, &data); err != nil {
			return hold, err
		}
		if op == "dns" {
			a.dns = dnsEditor{saved: data}
		}
		*d = data
	case "defaults":
		a.dns.confirm = "reset"
		p := a.servicePage(tr("恢复默认 DNS 设置？"), "tool:dnsBack")
		p.button(tr("取消"), "tool:dnsBack")
		p.primary(tr("重置"), "tool:confirmDNSReset")
		return p, nil
	case "dnsBack":
	case "dnsToggle":
		switch key {
		case "ipv6":
			d.NoIPv6 = !d.NoIPv6
		case "override":
			d.DNSDisabled = !d.DNSDisabled
		case "aaaa":
			if d.DNSDisabled {
				return hold, bad
			}
			d.NoAAAA = !d.NoAAAA
		case "mode":
			if d.DNSDisabled {
				return hold, bad
			}
			p := a.servicePage(tr("DNS模式"), "tool:dnsBack")
			for _, mode := range []string{"fake-ip", "redir-host"} {
				p.record("tool:dnsMode:"+mode, recordChoice(mode, mode == d.DNSMode))
			}
			p.recordGroup(0, 16, 4)
			return p, nil
		default:
			return hold, bad
		}
	case "dnsMode":
		if d.DNSDisabled || key != "redir-host" && key != "fake-ip" {
			return hold, bad
		}
		d.DNSMode = key
	case "dnsGroup", "saveGroup":
		if d.DNSDisabled {
			return hold, bad
		}
		var group dnsGroup
		for _, g := range d.groups() {
			if g.key == key {
				group = g
			}
		}
		if group.value == nil {
			return hold, bad
		}
		if op == "dnsGroup" {
			a.dns.group = key
			p := a.servicePage(group.title, "tool:dnsBack")
			p.record("", recordText(tr("每行一个地址"), 14, 400, "muted"))
			p.add("entry", group.title, "addresses", strings.ReplaceAll(*group.value, ",", "\n"))
			p.focus = "addresses"
			p.recordGroup(0, 16, 8)
			p.primary(tr("保存"), "tool:saveGroup:"+key)
			return p, nil
		}
		raw, ok := f["addresses"]
		if key != a.dns.group || !ok {
			return hold, bad
		}
		var addresses []string
		for _, line := range strings.Split(strings.ReplaceAll(raw, "\r", "\n"), "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			if strings.Contains(line, ",") {
				hold.notice = strings.ReplaceAll(tr("第 {0} 行地址无效。"), "{0}", strconv.Itoa(len(addresses)+1))
				return hold, nil
			}
			addresses = append(addresses, line)
		}
		value := strings.Join(addresses, ",")
		single := dnsForm{DNS: "1.1.1.1", DNSMode: "fake-ip", NoIPv6: d.NoIPv6}
		for _, g := range single.groups() {
			if g.key == key {
				*g.value = value
			}
		}
		if notice, err := a.checkDNS(single); err != nil || notice != "" {
			hold.notice = notice
			return hold, err
		}
		*group.value = value
	case "applyDNS", "confirmDNS":
		if *d == a.dns.saved || op == "confirmDNS" && a.dns.confirm != "apply" {
			return hold, bad
		}
		if notice, err := a.checkDNS(*d); err != nil || notice != "" {
			hold.notice = notice
			return hold, err
		}
		if a.status.Connected && op != "confirmDNS" {
			a.dns.confirm = "apply"
			p := a.servicePage(tr("应用 DNS 设置？"), "tool:dnsBack")
			p.note(tr("将应用新的 DNS 设置，网络可能短暂中断。"))
			p.button(tr("取消"), "tool:dnsBack")
			p.primary(tr("立即应用"), "tool:confirmDNS")
			return p, nil
		}
		var next toolPrefs
		if err := a.call("toolChange", d.input(), &next); err != nil {
			return hold, err
		}
		a.tools = next
		a.dns = dnsEditor{saved: *d, draft: *d}
		p := a.dnsPage()
		p.notice = yn(a.status.Connected, tr("DNS 设置已应用"), serviceText("已保存，下次连接时生效"))
		return p, nil
	default:
		return hold, bad
	}
	a.dns.confirm = ""
	a.dns.group = ""
	p := a.dnsPage()
	p.preserveScroll = op == "dnsToggle" || op == "dnsMode"
	return p, nil
}
func recordChoice(label string, selected bool) recordPart {
	return recordRow(12, recordText(label, 16, 400, "").flex(), recordIcon(yn(selected, "complete", "circle"), 22, yn(selected, "accent", "muted"))).atLeast(0, 44)
}
