package main

import (
	"errors"
	"slices"
	"strconv"
	"strings"

	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/client"
)

// 40 units for the disclosure control plus its 8-unit gap.
const routeDisclosureColumn = fcHeightIcon + 8

func (r item) hasDelay() bool {
	return r.detail != "" && r.routeChoice()
}

func (r item) routeRow() bool {
	return strings.HasPrefix(r.id, "choose:") || strings.HasPrefix(r.id, "fold:") || strings.HasPrefix(r.id, "group:")
}

// A manual-only group is a disclosure, never an automatic route.
func (r item) routeChoice() bool {
	return strings.HasPrefix(r.id, "choose:") || strings.HasPrefix(r.id, "group:")
}

func (r item) foldAction() string {
	if group, ok := strings.CutPrefix(r.id, "group:"); ok && group != "" {
		return "fold:" + group
	}
	return ""
}

func (r item) foldLabel() string {
	return yn(r.routeOpen, tr("收起分组"), tr("展开分组")) + " · " + r.text
}

func (r item) routeLabel() string {
	name := r.text
	if r.routeCount != "" {
		name += " · " + r.routeCount
	}
	if r.routeSelected {
		name = tr("已选择") + "  " + name
	}
	return name
}

func (a *app) resetDirectory() {
	a.expanded, a.searchExpanded, a.routeQuery = nil, nil, ""
}

func (a *app) directoryAction(op, id string) (page, error) {
	if !a.status.Logged || a.page != "lines" {
		return page{}, errors.New("invalid_input")
	}
	n := a.overview.Network
	switch op {
	case "search":
		if a.routeQuery != id {
			a.routeQuery, a.searchExpanded = id, nil
		}
		p := a.lines()
		p.focus = "query"
		return p, nil
	case "fold":
		if id == "" || !slices.ContainsFunc(client.RouteDirectory(n).Sections, func(g api.Group) bool { return g.ID == id }) {
			return page{}, errors.New("invalid_input")
		}
		if a.routeQuery == "" {
			if a.expanded == nil {
				a.expanded = make(map[string]bool)
			}
			a.expanded[id] = !a.expanded[id]
		} else {
			if a.searchExpanded == nil {
				a.searchExpanded = make(map[string]bool)
			}
			open, seen := a.searchExpanded[id]
			a.searchExpanded[id] = seen && !open
		}
		p := a.lines()
		p.focus = "fold:" + id
		return p, nil
	}
	return page{}, errors.New("invalid_input")
}

func (a *app) nodeRow(p *page, l api.Line) {
	selected := l.ID == a.selected && a.group == ""
	label := l.Name
	if a.status.Connected && !a.status.Recovering && a.status.Line == l.ID {
		label += "    ·    " + tr("当前连接")
	}
	p.rows = append(p.rows, item{kind: "button", text: label, id: "choose:" + l.ID, detail: a.delayLabel(l.ID), routeSelected: selected})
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
	p.backTo("home")
	n := a.overview.Network
	p.note(tr("选择方式") + " · " + a.choiceName())
	if a.status.Connected && !a.status.Recovering && a.status.Name != "" {
		p.note(tr("实际连接") + " · " + a.status.Name)
	}
	if len(n.Lines) == 0 {
		if n.Unavailable != "" {
			p.note(message(errors.New(n.Unavailable)))
		} else {
			p.note(tr("暂无可用节点"))
		}
		return p
	}
	d := client.RouteDirectory(n)
	p.add("entry", tr("搜索"), "query", a.routeQuery)
	query := strings.ToLower(a.routeQuery)
	p.measuring = a.latency.Running
	if query != "" {
		p.add("button", tr("搜索"), "route-search", "pair-left")
		p.add("button", tr("清除搜索"), "route-clear", "pair-right")
		p.button(retryText(p.measuring), "latency")
	} else {
		p.add("button", tr("搜索"), "route-search", "pair-left")
		p.add("button", retryText(p.measuring), "latency", "pair-right")
	}
	if d.ManualOnly {
		if a.group == "" {
			p.note(tr("当前节点仅支持手动选择，请指定一个节点。"))
		}
	} else if query == "" {
		chosen := a.selected == "" && a.group == ""
		p.add("button", tr(fcAuto), "choose:", a.autoDelay(d))
		p.rows[len(p.rows)-1].routeSelected = chosen
		p.groupServiceRows(len(p.rows) - 1)
	}
	if a.group != "" && client.SelectionError(n, "", a.group) != nil {
		p.note(a.groupProblem())
	}
	named := make(map[string]api.Line, len(n.Lines))
	for _, l := range n.Lines {
		named[l.ID] = l
	}
	first := a.expanded == nil
	if first {
		a.expanded = map[string]bool{}
	}
	found := false
	for _, g := range d.Sections {
		visible := g.Primary
		if query != "" && (g.ID == "" || !strings.Contains(strings.ToLower(groupName(g)), query)) {
			visible = make([]string, 0, len(g.Primary))
			for _, id := range g.Primary {
				if strings.Contains(strings.ToLower(named[id].Name), query) {
					visible = append(visible, id)
				}
			}
			if len(visible) == 0 {
				continue
			}
		}
		found = true
		start := len(p.rows)
		if g.ID == "" {
			if len(d.Sections) > 1 {
				p.heading(tr("其他节点"))
			}
		} else {
			if _, ok := a.expanded[g.ID]; !ok {
				a.expanded[g.ID] = a.group == "" && a.selected != "" && slices.Contains(g.Primary, a.selected)
			}
			open := a.expanded[g.ID]
			if query != "" {
				value, seen := a.searchExpanded[g.ID]
				open = !seen || value
			}
			count := len(g.Lines)
			if count == 0 {
				count = len(g.Primary)
			}
			label := strings.TrimSpace(g.Icon + "  " + groupName(g))
			action := "group:" + g.ID
			active := a.group == g.ID && len(g.Lines) > 0
			if len(g.Lines) == 0 {
				action = "fold:" + g.ID
				label = yn(open, "▾   ", "▸   ") + label + "    ·    " + tr("仅手动选择")
			}
			p.rows = append(p.rows, item{
				kind: "button", text: label, id: action, detail: a.groupDelay(g),
				routeSelected: active, routeCount: strconv.Itoa(count), routeOpen: open,
			})
			if first && active {
				p.focus = action
			}
			if !open {
				p.groupServiceRows(start)
				continue
			}
			if g.Description != "" {
				p.note(g.Description)
			}
		}
		for _, id := range visible {
			a.nodeRow(&p, named[id])
			if first && a.group == "" && a.selected == id {
				p.focus = "choose:" + id
			}
		}
		p.groupServiceRows(start)
	}
	if query != "" && !found {
		p.note(tr("没有匹配的内容"))
	}
	return p
}
