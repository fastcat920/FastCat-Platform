package main

import (
	"errors"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"fastcat.local/platform/sdk/client"
)

type mediaMenu struct {
	Services, Selected []string
	Recent             []client.Result
	ExitRegion         string
}

type toolPrefs struct {
	Library                           client.RuleStatus
	RulesHint                         string
	Auto, NoIPv6, NoAAAA, DNSDisabled bool
	Fallback, Bootstrap               string
	DNS                               string
	Rules                             []struct {
		Host   string
		Direct bool
	}
}

func (a *app) toolMenu() page {
	p := a.frame(tr("工具设置"))
	p.section = "profile"
	p.button(tr("返回"), "profile")
	p.button(tr("语言")+" · "+map[string]string{"zh": "简体中文", "en": "English", "": tr("跟随系统"), "system": tr("跟随系统")}[a.locale], "language")
	p.heading(tr("应用"))
	p.button(tr("主题")+" · "+map[string]string{"": tr("跟随系统"), "light": tr("浅色"), "dark": tr("深色")}[a.theme], "tool:theme")
	if !a.lab {
		if on, e := loginItem(nil); e == nil {
			p.button(tr("登录系统时启动")+" · "+yn(on, tr("已开启"), tr("已关闭")), "tool:launch")
		}
	}
	p.button(tr("启动时自动连接")+" · "+yn(a.tools.Auto, tr("已开启"), tr("已关闭")), "tool:auto")
	if a.tools.Auto {
		p.note(tr("启动后使用上次选择的连接方式。"))
	}
	p.heading(tr("网络"))
	p.button(tr("DNS 设置")+" · "+yn(a.tools.DNS == "" || a.tools.DNSDisabled, tr("自动"), tr("自定义")), "tool:dns")
	p.button(tr("自定义分流")+" · "+strconv.Itoa(len(a.tools.Rules)), "tool:rules")
	p.button(tr("服务状态"), "tool:network")
	p.button(tr("网络连通性"), "tool:lineCheck")
	p.button(tr("流媒体检测"), "tool:mediaCheck")
	p.heading(tr("其他"))
	p.button(tr("通知偏好"), "noticeSettings")
	p.button(tr("关于")+" · "+a.status.Remote.Version, "tool:about")
	return p
}

func (a *app) toolAction(arg string, f map[string]string) (page, error) {
	bad := errors.New("invalid_input")
	hold := page{keep: true}
	if !a.status.Logged || a.page != "tools" {
		return hold, bad
	}
	op, key, _ := strings.Cut(arg, ":")
	body := map[string]any{}
	v := a.tools
	sub := ""
	switch op {
	case "reportChat":
		draft := f["draft"]
		if !a.status.Remote.Features.Support || len(draft) > 6000 || !strings.HasPrefix(draft, "FastCat · ") {
			return hold, bad
		}
		p, err := a.open("support")
		if err != nil {
			a.page = "tools"
			return hold, err
		}
		p.relabel = false
		for i, r := range p.rows {
			if r.id == "text" && r.detail == "" {
				p.rows[i].detail = draft
				break
			}
		}
		return p, nil
	case "repair":
		if e := a.refresh(); e != nil {
			return hold, e
		}
		if key == "refresh" {
			return a.toolReport("network", "")
		}
		if a.status.Connected {
			if e := a.call("disconnect", nil, &a.status); e != nil {
				return hold, e
			}
		}
		if e := a.call("connect", map[string]any{"line": a.selected, "group": a.group, "mode": a.transportMode(), "system": a.system && !a.lab && !a.adapter}, &a.status); e != nil {
			return a.connectionFailure(e)
		}
		return a.toolReport("network", "")
	case "about":
		p := a.frame(tr("关于"))
		p.button(tr("返回"), "tool:back")
		a.config(&p)
		p.button(tr("运行日志"), "tool:toolLog")
		return p, nil
	case "theme":
		p := a.frame(tr("主题"))
		for _, item := range [][2]string{{"", tr("跟随系统")}, {"light", tr("浅色")}, {"dark", tr("深色")}} {
			p.button(yn(a.theme == item[0], "✓  ", "")+item[1], "tool:appearance:"+item[0])
		}
		p.button(tr("返回"), "tool:back")
		return p, nil
	case "appearance":
		if key != "" && key != "light" && key != "dark" {
			return hold, bad
		}
		if e := atomicFile(filepath.Join(a.dir, "theme"), []byte(key)); e != nil {
			return hold, e
		}
		a.theme = key
	case "launch":
		if a.lab {
			return hold, bad
		}
		on, e := loginItem(nil)
		if e != nil {
			return hold, e
		}
		next := !on
		if _, e = loginItem(&next); e != nil {
			return hold, e
		}
	case "auto":
		body = map[string]any{"action": "auto", "auto": !v.Auto}
	case "reconnect":
		if !a.status.Connected || (a.status.Remote.Update != nil && a.status.Remote.Update.Required) {
			return hold, bad
		}
		if e := a.call("disconnect", nil, &a.status); e != nil {
			return hold, e
		}
		return a.handle(event{action: "connect"})
	case "checkRules":
		if e := a.call("ruleCheck", nil, &a.tools); e != nil {
			return hold, e
		}
		sub = "rules"
	case "rules", "dns":
		sub = op
	case "save", "saveConnect", "ipv6", "aaaa", "defaults", "override":
		sub = "dns"
		if op == "defaults" {
			v = toolPrefs{}
		} else {
			v.DNS = f["resolver"]
			v.Fallback = f["fallback"]
			v.Bootstrap = f["bootstrap"]
			if op == "override" {
				v.DNSDisabled = !v.DNSDisabled
			}
			if op == "ipv6" {
				v.NoIPv6 = !v.NoIPv6
			}
			if op == "aaaa" {
				v.NoAAAA = !v.NoAAAA
			}
		}
		body = map[string]any{"action": "dns", "dns": v.DNS, "fallback": v.Fallback, "bootstrap": v.Bootstrap, "dnsDisabled": v.DNSDisabled, "noIPv6": v.NoIPv6, "noAAAA": v.NoAAAA}
	case "direct", "proxy":
		sub = "rules"
		body = map[string]any{"action": "add", "host": f["destination"], "direct": op == "direct"}
	case "edit", "changeDirect", "changeProxy", "up", "down", "remove", "flip":
		sub = "rules"
		i, e := strconv.Atoi(key)
		if e != nil || i < 0 || i >= len(v.Rules) {
			return hold, bad
		}
		if op == "edit" {
			p := a.frame(tr("编辑"))
			p.add("entry", tr("域名、IP 或 CIDR"), "destination", v.Rules[i].Host)
			p.button(tr("保存修改")+" · "+tr("代理"), "tool:changeProxy:"+key)
			p.button(tr("保存修改")+" · "+tr("直连"), "tool:changeDirect:"+key)
			p.button(tr("取消编辑"), "tool:rules")
			return p, nil
		}
		if op == "changeDirect" || op == "changeProxy" {
			body = map[string]any{"action": "edit", "index": i, "previous": v.Rules[i].Host, "host": f["destination"], "direct": op == "changeDirect"}
		} else {
			body = map[string]any{"action": op, "host": v.Rules[i].Host, "index": i}
		}
	case "toolLog", "toolLogClear", "errors", "toolLogPause", "toolLogResume":
		only := op == "errors"
		if only {
			op = "toolLog"
		}
		var data struct {
			Paused  bool
			Dropped int
			Events  []struct {
				Count            int
				At, Action, Code string
				OK               bool
			}
		}
		if e := a.call(op, nil, &data); e != nil {
			return hold, e
		}
		p := a.frame(tr("运行日志"))
		p.section = "toolLog"
		p.button(tr("返回"), "tool:about")
		query := strings.TrimSpace(f["logSearch"])
		p.add("entry", tr("搜索日志"), "logSearch", query)
		p.button(tr("刷新"), yn(only, "tool:errors", "tool:toolLog"))
		p.button(yn(data.Paused, tr("恢复记录"), tr("暂停记录")), yn(data.Paused, "tool:toolLogResume", "tool:toolLogPause"))
		if data.Dropped > 0 {
			p.note(tr("已移除旧记录") + " · " + strconv.Itoa(data.Dropped))
		}
		p.button(tr("仅看失败")+" · "+yn(only, tr("已开启"), tr("已关闭")), yn(only, "tool:toolLog", "tool:errors"))
		p.note(tr("仅保留最近 100 条应用记录供下次启动查看，退出账号后清除。不记录访问地址。"))
		if len(data.Events) == 0 {
			p.note(tr("暂无记录"))
		} else {
			p.button(tr("清空日志"), "tool:toolLogClear")
		}
		titles := map[string]string{"connect": tr("连接"), "disconnect": tr("断开"), "select": tr("选择线路"), "network": tr("服务状态"), "toolStatus": tr("服务状态"), "health": tr("连接"), "toolChange": tr("工具设置"), "mediaCheck": tr("流媒体检测"), "lineCheck": tr("网络连通性"), "remote": tr("检查更新")}
		titles["speed"] = tr("下载测速")
		titles["networkSync"] = tr("刷新配置")
		var lines []string
		for i := len(data.Events) - 1; i >= 0; i-- {
			e := data.Events[i]
			if only && e.OK {
				continue
			}
			line := e.At + " · " + titles[e.Action] + " · " + yn(e.Code == "", tr("成功"), e.Code)
			if e.Count > 1 {
				line += " × " + strconv.Itoa(e.Count)
			}
			if strings.Contains(strings.ToLower(line), strings.ToLower(query)) {
				lines = append(lines, line)
			}
		}
		if len(lines) > 0 {
			p.add("button", tr("复制筛选结果"), "copy:report", strings.Join(lines, "\n"))
		}
		for _, line := range lines {
			p.label(line)
		}
		return p, nil
	case "mediaCheck", "mediaToggle", "mediaClear", "mediaAll":
		if op == "mediaCheck" {
			var fresh mediaMenu
			if e := a.call("mediaList", nil, &fresh); e != nil {
				return hold, e
			}
			if len(fresh.Selected) == 0 {
				fresh.Selected = slices.Clone(fresh.Services)
			}
			fresh.Selected = slices.DeleteFunc(fresh.Selected, func(n string) bool { return !slices.Contains(fresh.Services, n) })
			a.mediaMenu = fresh
		}
		data := &a.mediaMenu
		switch op {
		case "mediaToggle":
			if !slices.Contains(data.Services, key) {
				return hold, bad
			}
			if i := slices.Index(data.Selected, key); i >= 0 {
				data.Selected = slices.Delete(data.Selected, i, i+1)
			} else {
				data.Selected = append(data.Selected, key)
			}
		case "mediaClear":
			data.Selected = nil
		case "mediaAll":
			data.Selected = slices.Clone(data.Services)
		}
		p := a.frame(tr("流媒体检测"))
		p.button(tr("返回"), "tool:back")
		if len(data.Services) == 0 {
			p.note(tr("面板暂未配置检测目标"))
		} else {
			p.note(tr("仅检测服务可达性，不代表可播放。"))
			if len(data.Recent) > 0 {
				p.heading(tr("上次检测（10 分钟内）"))
				for _, r := range data.Recent {
					text := yn(r.Status == "ok", tr("正常"), tr("检测失败"))
					if r.Detail != "" {
						text = tr(r.Detail)
					}
					p.label(r.Service + " · " + text + " " + r.Region)
				}
			}
			if len(data.Selected) > 0 {
				p.primary(tr("开始检测")+" · "+strconv.Itoa(len(data.Selected)), "tool:probeSelected")
			}
			p.button(tr("全选"), "tool:mediaAll")
			p.button(tr("清空选择"), "tool:mediaClear")
			for i, name := range data.Services {
				switch i {
				case 0:
					p.heading(tr("流媒体"))
				case 10:
					p.heading(tr("AI 服务"))
				case 16:
					p.heading(tr("面板检测项"))
				}
				p.button(yn(slices.Contains(data.Selected, name), "✓ ", "○ ")+name, "tool:mediaToggle:"+name)
			}
		}
		return p, nil
	case "probeSelected":
		if len(a.mediaMenu.Selected) == 0 {
			return hold, bad
		}
		return a.toolReport("mediaCheck", "")
	case "probe":
		return a.toolReport("mediaCheck", key)
	case "lineCheck":
		p := a.frame(tr("网络连通性"))
		p.add("entry", tr("检测域名"), "domain", "www.google.com")
		p.note(tr("本机请求使用系统路由，可能经过 VPN。测速最多使用 4 MiB 流量。"))
		p.primary(tr("开始检测"), "tool:runNetwork")
		p.button(tr("下载测速"), "tool:speed")
		p.button(tr("返回"), "tool:back")
		return p, nil
	case "runNetwork", "speed":
		return a.toolReport("lineCheck", f["domain"], op == "speed")
	case "network":
		return a.toolReport(op, "")
	case "back":
	default:
		return hold, bad
	}
	if len(body) > 0 {
		if sub == "dns" || body["action"] == "add" || body["action"] == "edit" {
			var check struct {
				OK            bool
				Reason, Field string
				Index         int
			}
			if err := a.call(yn(sub == "dns", "checkResolvers", "checkRule"), body, &check); err != nil {
				return hold, err
			}
			if !check.OK {
				note := tr(check.Reason)
				if check.Field != "" {
					note = map[string]string{"dns": tr("主 DNS"), "fallback": tr("备用 DNS"), "bootstrap": tr("引导 DNS（仅 IP）")}[check.Field] + " · " + note
				}
				if check.Index > 0 {
					note += " #" + strconv.Itoa(check.Index)
				}
				return page{keep: true, notice: note}, nil
			}
		}
		var next toolPrefs
		if e := a.call("toolChange", body, &next); e != nil {
			return hold, e
		}
		a.tools = next
		if op == "saveConnect" {
			return a.toolAction("reconnect", nil)
		}
	}
	if sub == "" {
		return a.toolMenu(), nil
	}
	p := a.frame(yn(sub == "rules", tr("自定义分流"), tr("DNS 设置")))
	p.button(tr("返回"), "tool:back")
	p.note(tr("保存后对新连接生效，现有连接保持不变"))
	if a.status.Connected && sub == "rules" {
		p.button(tr("应用并重连"), "tool:reconnect")
	}
	v = a.tools
	if sub == "dns" {
		p.note(tr("留空由落地解析。自定义 DNS 通过隧道查询，可能影响域名路由。"))
		p.note(tr("支持公网 IP、udp://、tcp://、tls://、https:// 和 quic://，多个地址用逗号隔开。"))
		p.add("entry", tr("主 DNS"), "resolver", v.DNS)
		p.add("entry", tr("备用 DNS"), "fallback", v.Fallback)
		p.add("entry", tr("引导 DNS（仅 IP）"), "bootstrap", v.Bootstrap)
		p.primary(tr("保存"), "tool:save")
		if a.status.Connected {
			p.button(tr("应用并重连"), "tool:saveConnect")
		}
		if v.DNS != "" {
			p.button(tr("覆盖 DNS")+" · "+yn(!v.DNSDisabled, tr("已开启"), tr("已关闭")), "tool:override")
		}
		p.button(tr("允许 IPv6 流量")+" · "+yn(!v.NoIPv6, tr("已开启"), tr("已关闭")), "tool:ipv6")
		if !v.NoIPv6 {
			p.button(tr("返回 IPv6 地址")+" · "+yn(!v.NoAAAA, tr("已开启"), tr("已关闭")), "tool:aaaa")
		}
		p.button(tr("恢复默认"), "tool:defaults")
	} else {
		lib := v.Library
		line := tr("分流规则库")
		if lib.Revision > 0 {
			line += " · V" + strconv.FormatInt(lib.Revision, 10) + " · " + date(lib.Updated)
		}
		p.heading(line)
		switch lib.State {
		case "retry":
			p.note(tr("更新失败，稍后重试"))
		case "updating":
			p.note(tr("正在更新"))
		case "ready":
			p.note(tr("已加载"))
		default:
			p.note(tr("内置规则"))
		}
		p.button(tr("检查规则更新"), "tool:checkRules")
		p.note(tr(v.RulesHint))
		p.field(tr("域名、IP 或 CIDR"), "destination")
		p.button(tr("添加规则")+" · "+tr("代理"), "tool:proxy")
		p.button(tr("添加规则")+" · "+tr("直连"), "tool:direct")
		for i, r := range v.Rules {
			key := strconv.Itoa(i)
			p.heading(r.Host + " · " + yn(r.Direct, tr("直连"), tr("代理")))
			p.button(tr("编辑"), "tool:edit:"+key)
			p.button(tr("切换直连与代理"), "tool:flip:"+key)
			if i > 0 {
				p.button(tr("上移"), "tool:up:"+key)
			}
			if i+1 < len(v.Rules) {
				p.button(tr("下移"), "tool:down:"+key)
			}
			p.button(tr("删除"), "tool:remove:"+key)
		}
	}
	return p, nil
}

func diagnosticRow(p *page, r client.Result, media bool) {
	status := map[string]string{"ok": tr("正常"), "timeout": tr("超时"), "certificate": tr("证书错误")}[r.Status]
	if status == "" {
		status = yn(r.HTTP > 0, "HTTP "+strconv.Itoa(r.HTTP), tr("无法连接"))
	}
	if r.Status == "warning" {
		status = tr("需留意")
	} else if r.Status == "skipped" {
		status = tr("已跳过")
	}
	if r.Detail != "" {
		status = tr(r.Detail)
	}
	if r.Region != "" {
		status += " · " + r.Region
	}
	if r.Millis > 0 {
		status += " · " + strconv.FormatInt(r.Millis, 10) + " ms"
	}
	if r.Value != "" {
		status += " · " + r.Value
	}
	name := r.Service
	if !media {
		name = tr(name)
	}
	p.label(name + " · " + status)
}
func (a *app) toolReport(op, service string, speed ...bool) (page, error) {
	// Service results are evaluated by the same engine on all hosts.
	var data struct {
		Repair, PlanBlocked, DevicesBlocked, Choose bool
		Report, ExitRegion, RepairAction            string
		Passed, Warning, Failed, Skipped            int
		Configured                                  bool
		Items                                       []client.Result
		Lines, MS, DNSMS, Services                  int
	}
	var input any
	if op == "network" {
		input = map[string]any{"connected": a.status.Connected}
	}
	if op == "lineCheck" {
		input = map[string]any{"full": true, "domain": service, "speed": len(speed) > 0 && speed[0], "connected": a.status.Connected}
	} else if op == "mediaCheck" && service == "" && len(a.mediaMenu.Selected) > 0 {
		input = map[string]any{"services": a.mediaMenu.Selected, "remember": true}
	} else if service != "" {
		input = map[string]any{"services": []string{service}}
	}
	if e := a.call(yn(op == "network", "toolStatus", op), input, &data); e != nil {
		return page{keep: true}, e
	}
	p := a.frame(map[string]string{"network": tr("服务状态"), "lineCheck": tr("网络连通性"), "mediaCheck": tr("流媒体检测")}[op])
	p.button(tr("返回"), yn(op == "mediaCheck", "tool:mediaCheck", "tool:back"))
	{
		if op == "mediaCheck" {
			if data.ExitRegion != "" {
				p.label(tr("出口地区") + " · " + data.ExitRegion)
			}
			p.note(yn(data.Configured, tr("仅检测服务可达性，不代表可播放。"), tr("面板暂未配置检测目标")))
		}
		if op == "lineCheck" && len(data.Items) == 0 {
			p.note(tr("尚无可检测的线路"))
		}
		section := ""
		for _, r := range data.Items {
			if section != r.Section {
				section = r.Section
				if section != "" {
					p.heading(tr(section))
				}
			}
			diagnosticRow(&p, r, op == "mediaCheck")
		}
	}
	if len(data.Items) > 0 {
		p.note(tr("正常") + " " + strconv.Itoa(data.Passed) + " · " + tr("需留意") + " " + strconv.Itoa(data.Warning) + " · " + tr("失败") + " " + strconv.Itoa(data.Failed) + " · " + tr("已跳过") + " " + strconv.Itoa(data.Skipped))
	}
	if data.PlanBlocked && !a.status.Remote.HideStore {
		p.button(tr("查看套餐"), "store")
	} else if data.DevicesBlocked {
		p.button(tr("设备管理"), "devices")
	} else if data.Choose {
		p.button(tr("选择线路"), "lines")
	} else if data.Repair {
		p.note(yn(data.RepairAction == "connect", tr("刷新配置并重新连接 VPN，网络会短暂中断。"), tr("仅刷新配置并复检，保留当前连接。")))
		p.button(tr("一键修复并复检"), "tool:repair:"+data.RepairAction)
	}
	if data.Report != "" {
		p.add("button", tr("复制报告"), "copy:report", data.Report)
		if a.status.Remote.Features.Support {
			p.button(tr("将报告填入客服对话"), "tool:reportChat")
			p.note(tr("报告可在输入框中编辑，点击发送后客服才能收到。"))
		}
	}
	if op == "lineCheck" {
		p.add("entry", tr("检测域名"), "domain", service)
		p.button(tr("重新检测"), "tool:runNetwork")
		p.button(tr("下载测速"), "tool:speed")
	} else {
		p.button(tr("重新检测"), yn(op == "mediaCheck", "tool:probe:"+service, "tool:"+op))
	}
	return p, nil
}
