package main

import (
	"fmt"
	"strings"
	"time"
)

// Only these eight pages use the original service wording. In particular a
// payment status on a receipt need not change the strings in the checkout.
func serviceText(label string) string {
	if useEnglish.Load() {
		if translated, ok := english["服务页·"+label]; ok {
			return translated
		}
	}
	return tr(label)
}
func serviceTime(sec int64) string {
	if sec <= 0 {
		return "—"
	}
	return time.Unix(sec, 0).Format("2006-01-02 15:04")
}
func serviceBytes(b int64) string {
	if b <= 0 {
		return "0 B"
	}
	units := [...]string{"B", "KB", "MB", "GB"}
	n := float64(b)
	k := 0
	for n >= 1024 && k < len(units)-1 {
		n /= 1024
		k++
	}
	digits := 2
	if n >= 100 {
		digits = 0
	} else if n >= 10 {
		digits = 1
	}
	return fmt.Sprintf("%.*f %s", digits, n, units[k])
}

// A record is one native row. GTK maps groups to boxes and wrapping labels.
// Win32 measures the same groups with its native fonts for owner drawing.
// Controls stay separate native focus targets, including remove and copy.
type recordPart struct {
	kind, text, icon, tone          string
	font, weight                    int
	gap, px, py, radius, minW, minH int
	fill, outline                   string
	align                           string
	oneLine, grow, top, equal       bool
	children                        []recordPart
}

func (n recordPart) noWrap() recordPart          { n.oneLine = true; return n }
func (n recordPart) flex() recordPart            { n.grow = true; return n }
func (n recordPart) aligned(a string) recordPart { n.align = a; return n }
func (n recordPart) padded(x, y int) recordPart  { n.px = x; n.py = y; return n }
func (n recordPart) atLeast(w, h int) recordPart { n.minW = w; n.minH = h; return n }
func (n recordPart) background(tone string, radius int) recordPart {
	n.fill = tone
	n.radius = radius
	return n
}
func (n recordPart) label() string {
	if n.text != "" {
		return n.text
	}
	var chunks []string
	for _, c := range n.children {
		if s := c.label(); s != "" {
			chunks = append(chunks, s)
		}
	}
	return strings.Join(chunks, " · ")
}
func recordText(s string, size, weight int, tone string) recordPart {
	return recordPart{kind: "text", text: s, font: size, weight: weight, tone: tone}
}
func recordIcon(icon string, size int, tone string) recordPart {
	return recordPart{kind: "icon", icon: icon, font: size, tone: tone, minW: size, minH: size}
}
func recordRow(gap int, children ...recordPart) recordPart {
	return recordPart{kind: "row", gap: gap, children: children}
}
func recordColumn(gap int, children ...recordPart) recordPart {
	return recordPart{kind: "column", gap: gap, children: children}
}
func recordPill(label, tone string, padding int) recordPart {
	return recordText(label, 12, ynWeight(padding == 4, 600, 500), tone).padded(8, padding).background(tone, 8)
}
func ynWeight(b bool, yes, no int) int {
	if b {
		return yes
	}
	return no
}

func (a *app) servicePage(title, back string) page {
	p := a.frame(title)
	p.records = true
	p.backTo(back)
	return p
}
func (p *page) record(id string, n recordPart) *item {
	p.records = true
	p.rows = append(p.rows, item{kind: yn(id != "", "button", "record"), text: n.label(), id: id, record: &n})
	return &p.rows[len(p.rows)-1]
}
func (p *page) recordWithAction(n recordPart, title, icon, tone, id string) *item {
	p.record("", n).detail = "record-left"
	action := p.record(id, recordIcon(icon, ynWeight(icon == "copy", 15, 24), tone).atLeast(44, 44).aligned("center"))
	action.text = title
	action.iconAction = true
	return action
}
func (p *page) recordGroup(start, inset, gap int) {
	p.groupServiceRows(start)
	for i := start; i < len(p.rows); i++ {
		p.rows[i].cardPad = inset
		p.rows[i].cardGap = gap
	}
}
func (p *page) recordSection(label string) {
	p.record("", recordText(label, 14, 500, "muted"))
}
func (p *page) emptyRecords(icon, title string, explanation ...string) {
	col := recordColumn(16, recordIcon(icon, 64, "muted").aligned("center"), recordText(title, 16, 500, "muted").aligned("center"))
	for _, text := range explanation {
		col.children = append(col.children, recordText(text, 14, 400, "muted").aligned("center"))
	}
	p.record("", col.atLeast(0, 240))
}
func (p *page) recordRefresh(action string) {
	p.support = shortcut(action, tr("刷新"))
}
