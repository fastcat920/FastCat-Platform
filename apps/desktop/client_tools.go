package main

import (
	"errors"
	"path/filepath"
	"strconv"
	"strings"

	"fastcat.local/platform/design/brand"
	"fastcat.local/platform/sdk/client"
)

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
	p.backTo("profile")
	p.heading(tr("应用"))
	start := len(p.rows)
	p.menu(tr("语言"), map[string]string{"zh": "简体中文", "en": "English", "": tr("跟随系统"), "system": tr("跟随系统")}[a.locale], "language")
	p.menu(tr("主题"), map[string]string{"": tr("跟随系统"), "light": tr("浅色"), "dark": tr("深色")}[a.theme], "tool:theme")
	if !a.lab {
		if on, e := loginItem(nil); e == nil {
			p.preference(tr("登录系统时启动"), on, "tool:launch")
		}
	}
	p.preference(tr("启动时自动连接"), a.tools.Auto, "tool:auto")
	if a.tools.Auto {
		p.note(tr("启动后使用上次选择的连接方式。"))
	}
	p.groupServiceRows(start)
	p.heading(tr("网络"))
	start = len(p.rows)
	p.menu(tr("DNS"), yn(a.tools.DNS == "" || a.tools.DNSDisabled, tr("自动"), tr("自定义")), "tool:dns")
	p.menu(tr("自定义分流"), strconv.Itoa(len(a.tools.Rules)), "tool:rules")
	p.menu(tr("服务状态"), "", "tool:network")
	p.menu(tr("网络诊断"), "", "tool:lineCheck")
	p.menu(tr("流媒体与 AI 检测"), "", "tool:mediaCheck")
	p.groupServiceRows(start)
	p.heading(tr("其他"))
	start = len(p.rows)
	p.menu(tr("通知偏好"), "", "noticeSettings")
	p.menu(tr("关于"), a.status.Remote.Version, "tool:about")
	p.groupServiceRows(start)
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
	case "repair", "confirmRepair":
		if op == "repair" && key == "connect" {
			p := a.servicePage(tr("一键修复"), "tool:network")
			p.note(tr("修复将重新建立 VPN 连接，网络可能短暂中断。"))
			p.button(tr("取消"), "tool:network")
			p.primary(tr("继续"), "tool:confirmRepair:connect")
			return p, nil
		}
		if key != "refresh" && key != "connect" {
			return hold, bad
		}
		if e := a.refresh(); e != nil {
			return hold, e
		}
		if key == "refresh" {
			return a.runChecks("toolStatus", "")
		}
		if a.status.Connected {
			if e := a.call("disconnect", nil, &a.status); e != nil {
				return hold, e
			}
		}
		if e := a.call("connect", a.connectionArgs(), &a.status); e != nil {
			return a.connectionFailure(e)
		}
		return a.runChecks("toolStatus", "")
	case "about":
		return a.aboutPage("tool:back"), nil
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
	case "rules":
		sub = op
	case "dns", "defaults", "confirmDNSReset", "dnsBack", "dnsToggle", "dnsMode", "dnsGroup", "saveGroup", "applyDNS", "confirmDNS":
		return a.dnsAction(op, key, f)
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
	case "mediaCheck", "probeSelected", "mediaFull", "mediaCustom", "mediaSave", "mediaToggle", "mediaAll", "mediaCancel":
		return a.mediaAction(op, key)
	case "network":
		return a.openChecks("toolStatus")
	case "lineCheck":
		return a.openChecks("lineCheck")
	case "runStatus":
		return a.runChecks("toolStatus", "")
	case "runNetwork":
		return a.runChecks("lineCheck", strings.TrimSpace(f["domain"]))
	case "back":
	default:
		return hold, bad
	}
	if len(body) > 0 {
		if body["action"] == "add" || body["action"] == "edit" {
			var check struct {
				OK            bool
				Reason, Field string
				Index         int
			}
			if err := a.call("checkRule", body, &check); err != nil {
				return hold, err
			}
			if !check.OK {
				note := tr(check.Reason)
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
	}
	if sub == "" {
		return a.toolMenu(), nil
	}
	p := a.frame(tr("自定义分流"))
	p.button(tr("返回"), "tool:back")
	p.note(tr("保存后对新连接生效，现有连接保持不变"))
	if a.status.Connected {
		p.button(tr("应用并重连"), "tool:reconnect")
	}
	v = a.tools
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
	return p, nil
}

func (a *app) aboutPage(back string) page {
	p := a.frame(tr("关于"))
	p.backTo(back)
	p.rows = append(p.rows, item{kind: "image", image: brand.Logo, detail: "brand"})
	p.heading(tr("快猫"))
	a.config(&p)
	p.menu(tr("运行日志"), "", "tool:toolLog")
	p.groupServiceRows(0)
	return p
}
