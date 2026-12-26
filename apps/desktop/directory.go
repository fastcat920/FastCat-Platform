package main

import (
	"errors"
	"slices"
	"strconv"
	"strings"

	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/client"
)

func (r item) hasDelay() bool {
	return r.detail != "" && (strings.HasPrefix(r.id, "choose:") || strings.HasPrefix(r.id, "fold:"))
}

func (a *app) directoryAction(op, id string) (page, error) {
	if !a.status.Logged || a.page != "lines" {
		return page{}, errors.New("invalid_input")
	}
	n := a.overview.Network
	switch op {
	case "fold":
		if id == "" || !slices.ContainsFunc(client.RouteDirectory(n).Sections, func(g api.Group) bool { return g.ID == id }) {
			return page{}, errors.New("invalid_input")
		}
		if a.expanded == nil {
			a.expanded = map[string]bool{}
		}
		a.expanded[id] = !a.expanded[id]
		p := a.lines()
		p.focus = "fold:" + id
		return p, nil
	}
	return page{}, errors.New("invalid_input")
}

func (a *app) nodeRow(p *page, l api.Line) {
	label := yn(l.ID == a.selected && a.group == "", "✓   ", "") + l.Name
	if rate := l.RateLabel(); rate != "" {
		label += "    ·    " + rate
	}
	if a.status.Connected && a.status.Line == l.ID {
		label += "    ·    " + tr("当前连接")
	}
	p.rows = append(p.rows, item{kind: "button", text: label, id: "choose:" + l.ID, detail: a.delayLabel(l.ID)})
}

func (a *app) groupProblem() string {
	for _, g := range a.overview.Network.Groups {
		if g.ID == a.group && g.ManualOnly {
			return tr("选中的分组已关闭自动优选，请手动选择节点。")
		}
	}
	return tr("该分组暂无可用线路")
}

func (a *app) lines() page {
	p := a.frame(tr("选择线路"))
	n := a.overview.Network
	if a.status.Connected {
		p.note(tr("已连接 · ") + a.status.Name)
	}
	if len(n.Lines) == 0 {
		if n.Unavailable != "" {
			p.note(message(errors.New(n.Unavailable)))
		} else {
			p.note(tr("暂无可用节点"))
		}
		p.button(tr("返回"), "home")
		return p
	}
	d := client.RouteDirectory(n)
	if d.ManualOnly {
		if a.group == "" {
			p.note(tr("当前节点仅支持手动选择，请指定一个节点。"))
		}
	} else {
		p.button(yn(a.selected == "" && a.group == "", "✓   ", "")+tr(fcAuto), "choose:")
	}
	if a.group != "" && client.SelectionError(n, "", a.group) != nil {
		p.note(a.groupProblem())
	}
	named := make(map[string]api.Line, len(n.Lines))
	for _, l := range n.Lines {
		named[l.ID] = l
	}
	p.measuring = a.latency.Running
	p.button(retryText(p.measuring), "latency")
	if a.expanded == nil {
		a.expanded = map[string]bool{}
	}
	initial := ""
	if len(d.Sections) > 0 {
		initial = d.Sections[0].ID
	}
	for _, g := range d.Sections {
		if a.group != "" && a.group == g.ID || a.group == "" && slices.Contains(g.Primary, yn(a.selected != "", a.selected, a.status.Line)) {
			initial = g.ID
			break
		}
	}
	for _, g := range d.Sections {
		if g.ID == "" {
			if len(d.Sections) > 1 {
				p.heading(tr("其他节点"))
			}
		} else {
			if _, ok := a.expanded[g.ID]; !ok {
				a.expanded[g.ID] = g.ID == initial
			}
			open := a.expanded[g.ID]
			count := len(g.Lines)
			if count == 0 {
				count = len(g.Primary)
			}
			label := yn(open, "▾   ", "▸   ") + strings.TrimSpace(g.Icon+"  "+groupName(g)) + "   ·   " + strconv.Itoa(count)
			active := a.group == g.ID && len(g.Lines) > 0
			if active {
				label += "   ✓"
			}
			if len(g.Lines) == 0 {
				label += "    ·    " + tr("仅手动选择")
			}
			p.add("button", label, "fold:"+g.ID, a.groupDelay(g))
			if !open {
				continue
			}
			if g.Description != "" {
				p.note(g.Description)
			}
			if len(g.Lines) > 0 {
				p.button(yn(active, "✓   ", "")+tr(fcGroup), "group:"+g.ID)
			}
		}
		for _, id := range g.Primary {
			a.nodeRow(&p, named[id])
		}
	}
	p.button(tr("返回"), "home")
	return p
}
