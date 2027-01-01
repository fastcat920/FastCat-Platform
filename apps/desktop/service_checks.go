package main

import (
	"errors"
	"fmt"
	"net"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"fastcat.local/platform/sdk/client"
)

// The three services use the same report schema and the same progress layout.
// Completed results stay in the engine, scoped to the session, route and target.
type checkReport struct {
	CheckedAt                                   int64
	Repair, PlanBlocked, DevicesBlocked, Choose bool
	Report, RepairAction                        string
	Items                                       []client.Result
}
type mediaMenu struct {
	Custom             bool
	Services, Selected []string
	Snapshot           checkReport
	draft              []string
}
type checkPage struct {
	op, domain, node  string
	connected, custom bool
	data              checkReport
}

func (m mediaMenu) targets() []string {
	if !m.Custom {
		return m.Services
	}
	return slices.DeleteFunc(slices.Clone(m.Services), func(name string) bool { return !slices.Contains(m.Selected, name) })
}
func (m *mediaMenu) prepare() {
	if len(m.Selected) == 0 {
		m.Selected = slices.Clone(m.Services)
		m.Custom = false
	}
}

var domainPattern = regexp.MustCompile("^[a-zA-Z0-9-]+$")

func validProbeName(host string) bool {
	if len(host) > 253 || !strings.Contains(host, ".") || !strings.ContainsAny(host, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ") {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) > 63 || !domainPattern.MatchString(label) || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
	}
	return true
}

// Do not identify the virtual VPN adapter or guess when the uplink is
// ambiguous. The report can use its normal interface fallback in that case.
func checkInterface() string {
	interfaces, err := net.Interfaces()
	if err != nil {
		return ""
	}
	kind := ""
	for _, n := range interfaces {
		if n.Flags&net.FlagUp == 0 || n.Flags&(net.FlagLoopback|net.FlagPointToPoint) != 0 {
			continue
		}
		name := strings.ToLower(n.Name)
		var next string
		switch {
		case strings.HasPrefix(name, "wl"), strings.HasPrefix(name, "wi-fi"):
			next = "Wi-Fi"
		case strings.HasPrefix(name, "en"), strings.HasPrefix(name, "eth"), strings.HasPrefix(name, "以太网"):
			next = "Ethernet"
		default:
			continue
		}
		if kind != "" && kind != next {
			return ""
		}
		kind = next
	}
	return kind
}

func (a *app) checkInput(op, domain string) map[string]any {
	input := map[string]any{"connected": a.status.Connected, "actual": yn(a.status.Connected, a.status.Line, "")}
	if op == "lineCheck" {
		input["domain"] = domain
	}
	return input
}

func (a *app) openChecks(op string) (page, error) {
	c := checkPage{op: op, domain: "www.google.com"}
	input := a.checkInput(op, c.domain)
	if op == "mediaCheck" {
		var m mediaMenu
		if err := a.call("mediaList", input, &m); err != nil {
			return page{keep: true}, err
		}
		m.prepare()
		a.mediaMenu = m
		c.data = m.Snapshot
	} else {
		input["page"] = op
		if err := a.call("diagnosticHistory", input, &c.data); err != nil {
			return page{keep: true}, err
		}
	}
	return a.checksPage(c), nil
}

func (a *app) runChecks(op, domain string) (page, error) {
	if op != "toolStatus" && !a.status.Connected {
		return page{keep: true, notice: tr("请先连接 VPN，再开始检测。")}, nil
	}
	if op == "lineCheck" && !validProbeName(domain) {
		return page{keep: true, notice: tr("请输入有效域名，不包含协议或路径。")}, nil
	}
	c := checkPage{op: op, domain: domain}
	input := a.checkInput(op, domain)
	switch op {
	case "toolStatus":
		input["recovering"] = a.status.Recovering
	case "mediaCheck":
		targets := a.mediaMenu.targets()
		if len(targets) == 0 {
			return a.openChecks(op)
		}
		input["services"] = targets
	case "lineCheck":
		input["full"] = true
		input["interface"] = checkInterface()
		input["includeDownload"] = true
	default:
		return page{keep: true}, errors.New("invalid_input")
	}
	if err := a.call(op, input, &c.data); err != nil {
		return page{keep: true}, err
	}
	return a.checksPage(c), nil
}

func (a *app) checksPage(c checkPage) page {
	c.connected = a.status.Connected
	c.node = yn(c.connected, a.status.Name, "")
	c.custom = a.mediaMenu.Custom
	if c.op == "mediaCheck" {
		a.lastMedia = c
	}
	p := a.servicePage(c.title(), "tool:back")
	p.check = &c
	c.render(&p, nil, false)
	return p
}
func (c checkPage) title() string {
	switch c.op {
	case "toolStatus":
		return tr("服务状态")
	case "lineCheck":
		return tr("网络诊断")
	default:
		return tr("流媒体与 AI 检测")
	}
}
func (c checkPage) render(p *page, progress *checkProgress, stopped bool) {
	media, status := c.op == "mediaCheck", c.op == "toolStatus"
	pending := progress != nil && !stopped
	icon, title, action, hint := "network_check_outlined", c.title(), "tool:runNetwork", tr("本机项目使用系统路由，可能受 VPN 影响；节点项目经当前代理检测。")
	if media {
		icon, title, action, hint = "live_tv_outlined", serviceText("流媒体与 AI 服务"), "tool:probeSelected", tr("通过当前节点检测服务可访问性；可访问不代表会员内容已解锁。")
	} else if status {
		icon, action, hint = "health_and_safety_outlined", "tool:runStatus", tr("仅检测当前使用的业务接口和网关接口。")
	}
	report := c.data
	if progress != nil {
		report = checkReport{Items: progress.Items}
	}
	phase := yn(len(report.Items) == 0, serviceText("尚未检测"), tr("最近一次结果"))
	if pending {
		phase = serviceText("正在检测")
	} else if stopped {
		phase = serviceText("检测已停止")
	}
	p.record("", recordRow(8, recordIcon(icon, 28, "accent"), recordColumn(4, recordText(title, 16, 400, ""), recordText(phase, 12, 400, "muted")).flex()))
	if media {
		for i, choice := range []string{tr("完整"), tr("自定义")} {
			active := c.custom == (i == 1)
			n := recordText(choice, 14, 500, yn(active, "", "muted")).aligned("center").atLeast(0, 36).background(yn(active, "page", "muted"), 18)
			r := p.record(yn(i == 0, "tool:mediaFull", "tool:mediaCustom"), n)
			r.detail = yn(i == 0, "segment-left", "segment-right")
			r.disabled = pending
		}
	}
	if !status && !c.connected {
		p.record("", recordText(tr("请先连接 VPN，再开始检测。"), 14, 400, "muted"))
	}
	if c.op == "lineCheck" {
		p.add("entry", tr("检测域名"), "domain", c.domain)
		p.rows[len(p.rows)-1].disabled = pending
	}
	if c.node != "" && (len(report.Items) != 0 || pending) {
		p.record("", recordText(strings.ReplaceAll(tr("当前节点：{0}"), "{0}", c.node), 14, 400, ""))
	}
	p.record("", recordText(hint, 12, 400, "muted"))
	if len(report.Items) > 0 || pending {
		total, done := len(report.Items), len(report.Items)
		if progress != nil {
			total = max(total, progress.Total)
		}
		if progress != nil && progress.Stage == "download" {
			total = max(1, progress.Total)
			done = progress.Done
		}
		label := fmt.Sprintf("%d / %d", done, total)
		if progress != nil && progress.Stage == "download" {
			label += " KiB"
		}
		p.add("progress", serviceText("检测进度"), "", strconv.Itoa(min(100, done*100/max(1, total))))
		p.record("", recordText(label, 12, 400, ""))
		counts := map[string]int{}
		for _, r := range report.Items {
			tone, _ := resultTone(r.Status)
			counts[tone]++
		}
		summary := recordRow(12)
		summary.equal = true
		for _, s := range []string{"ok", "warning", "offline"} {
			tone, label := resultTone(s)
			summary.children = append(summary.children, recordColumn(4, recordText(strconv.Itoa(counts[tone]), 18, 500, tone).aligned("center"),
				recordText(label, 12, 400, "").aligned("center")).padded(8, 8).background(tone, 10).flex())
		}
		p.record("", summary)
	}
	if pending {
		p.primary(tr("停止检测"), "tool:stop")
	} else {
		p.primary(yn(len(report.Items) == 0 && !stopped, serviceText("开始检测"), serviceText("重新检测")), action)
		p.rows[len(p.rows)-1].disabled = !status && !c.connected
	}
	if status {
		if report.Repair {
			p.button(tr("一键修复"), "tool:repair:"+report.RepairAction)
		}
		if report.PlanBlocked && !p.hiddenStore() {
			p.button(tr("查看套餐"), "store")
		}
		if report.DevicesBlocked {
			p.button(tr("设备管理"), "devices")
		}
		if report.Choose {
			p.button(tr("选择线路"), "lines")
		}
	}
	if c.op == "lineCheck" {
		p.record("", recordText(tr("诊断会通过当前节点进行下载测速，最多持续 10 秒，可能消耗最多 100 MB 流量。"), 12, 400, "muted"))
	}
	if report.CheckedAt > 0 {
		p.record("", recordText(strings.ReplaceAll(tr("检测时间：{0}"), "{0}", serviceTime(report.CheckedAt)), 12, 400, "muted"))
	}
	p.recordGroup(0, 16, 12)
	for i := 0; i < len(report.Items); {
		section := report.Items[i].Section
		p.recordSection(yn(section == "", tr("检测结果"), tr(section)))
		start := len(p.rows)
		for i < len(report.Items) && report.Items[i].Section == section {
			if len(p.rows) > start {
				p.record("", recordPart{kind: "divider"})
			}
			diagnosticRow(p, report.Items[i], media)
			i++
		}
		p.recordGroup(start, 16, 12)
	}
	if report.Report != "" {
		p.support = shortcut("copy:report", tr("复制报告"))
		p.support.detail = report.Report
	}
}

func (p *page) hiddenStore() bool {
	return !slices.ContainsFunc(p.tabs, func(r item) bool { return r.id == "store" })
}

func resultTone(status string) (string, string) {
	switch status {
	case "ok":
		return "success", serviceText("正常")
	case "warning", "restricted", "verification", "uncertain", "originalsOnly":
		return "warning", tr("需留意")
	case "skipped":
		return "muted", tr("已跳过")
	default:
		return "failure", tr("失败")
	}
}
func diagnosticRow(p *page, r client.Result, media bool) {
	tone, label := resultTone(r.Status)
	if r.Status == "timeout" {
		label = serviceText("超时")
	} else if r.Status == "certificate" {
		label = tr("证书错误")
	} else if r.Stage == "download" && r.Status == "ok" {
		label = r.Value
	}
	var detail []string
	note := tr(r.Detail)
	for _, v := range []string{r.Region, yn(note != label, note, ""), yn(r.Stage != "download", r.Value, "")} {
		if v != "" {
			detail = append(detail, v)
		}
	}
	if r.Stage != "download" && r.Millis > 0 {
		detail = append(detail, fmt.Sprintf("%d ms", r.Millis))
	}
	if note == "" && r.HTTP > 0 && r.Status != "ok" {
		detail = append(detail, fmt.Sprintf("HTTP %d", r.HTTP))
	}
	n := recordRow(12)
	n.top = true
	if media {
		icon := map[string]string{"YouTube Premium": "play", "TikTok": "music", "Crunchyroll": "play", "DAZN": "ball", "Apple TV+": "live_tv_outlined", "BBC iPlayer": "live_tv_outlined", "Prime Video": "live_tv_outlined"}[r.Service]
		if icon == "" {
			icon = yn(r.Section == "AI 服务", "sparkles", "film")
		}
		n.children = append(n.children, recordIcon(icon, 22, "accent"))
	}
	body := recordColumn(6, recordText(yn(media, r.Service, tr(r.Service)), 16, 400, "")).flex()
	if len(detail) > 0 {
		body.children = append(body.children, recordText(strings.Join(detail, " · "), 12, 400, "muted"))
	}
	icon := map[string]string{"success": "complete", "warning": "warning", "failure": "rejected", "muted": "skipped"}[tone]
	n.children = append(n.children, body, recordRow(4, recordIcon(icon, 16, tone), recordText(label, 12, 500, tone).noWrap()))
	p.record("", n)
}

type checkProgress struct {
	Stage       string
	Total, Done int
	Items       []client.Result
}

func (a *app) mediaAction(op, key string) (page, error) {
	m := &a.mediaMenu
	bad := errors.New("invalid_input")
	hold := page{keep: true}
	switch op {
	case "mediaCheck":
		return a.openChecks("mediaCheck")
	case "probeSelected":
		return a.runChecks("mediaCheck", "")
	case "mediaCancel":
		m.draft = nil
		return a.checksPage(a.lastMedia), nil
	case "mediaCustom":
		if len(m.Services) == 0 {
			return a.openChecks("mediaCheck")
		}
		if len(m.Selected) == 0 {
			m.draft = slices.Clone(m.Services)
		} else {
			m.draft = slices.Clone(m.Selected)
		}
	case "mediaToggle":
		if m.draft == nil || !slices.Contains(m.Services, key) {
			return hold, bad
		}
		if i := slices.Index(m.draft, key); i >= 0 {
			m.draft = slices.Delete(m.draft, i, i+1)
		} else {
			m.draft = append(m.draft, key)
		}
	case "mediaAll":
		if m.draft == nil {
			return hold, bad
		}
		if len(m.draft) == len(m.Services) {
			m.draft = []string{}
		} else {
			m.draft = slices.Clone(m.Services)
		}
	case "mediaFull", "mediaSave":
		if op == "mediaFull" && !m.Custom {
			return hold, nil
		}
		if op == "mediaSave" && len(m.draft) == 0 {
			return hold, bad
		}
		var fresh mediaMenu
		if err := a.call("mediaChoice", map[string]any{"custom": op == "mediaSave", "services": m.draft}, &fresh); err != nil {
			return hold, err
		}
		fresh.prepare()
		a.mediaMenu = fresh
		return a.checksPage(checkPage{op: "mediaCheck"}), nil
	default:
		return hold, bad
	}
	p := a.servicePage(tr("选择检测项目"), "tool:mediaCancel")
	p.support = shortcut("tool:mediaSave", serviceText("确定"))
	p.support.disabled = len(m.draft) == 0
	p.record("tool:mediaAll", recordChoice(tr("全选"), len(m.draft) == len(m.Services)))
	p.recordGroup(0, 16, 0)
	for _, g := range []struct {
		title      string
		start, end int
	}{{tr("流媒体"), 0, 10}, {tr("AI 服务"), 10, 16}, {tr("面板检测项"), 16, len(m.Services)}} {
		if len(m.Services) <= g.start {
			continue
		}
		p.recordSection(g.title)
		start := len(p.rows)
		for _, name := range m.Services[g.start:min(g.end, len(m.Services))] {
			if len(p.rows) > start {
				p.record("", recordPart{kind: "divider"})
			}
			p.record("tool:mediaToggle:"+name, recordChoice(name, slices.Contains(m.draft, name)))
		}
		p.recordGroup(start, 16, 4)
	}
	p.preserveScroll = op != "mediaCustom"
	return p, nil
}
