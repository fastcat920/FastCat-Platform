package main

import "strings"

// Text remains available as a complete accessible name. The native views lay
// out title and subtitle separately from the right-aligned status and value.
type serviceSummary struct {
	title, subtitle string
	status, value   string
	tone            string
}

func (p *page) service(info serviceSummary) {
	var fields []string
	for _, s := range []string{info.title, info.status, info.subtitle, info.value} {
		if s != "" {
			fields = append(fields, s)
		}
	}
	p.rows = append(p.rows, item{kind: "summary", text: strings.Join(fields, " · "), summary: &info})
}

func (p *page) groupServiceRows(start int) {
	for i := start; i < len(p.rows); i++ {
		p.rows[i].serviceCard = start + 1
	}
}

func (r item) guideDate() string {
	if r.value == "" {
		return ""
	}
	return strings.Replace(tr("更新于 {0}"), "{0}", r.value, 1)
}

func (p *page) metricPair(labels, values [2]string) {
	for i, pos := range []string{"pair-left", "pair-right"} {
		p.rows = append(p.rows, item{kind: "metric", text: labels[i], value: values[i], detail: pos})
	}
}

const authFormWidth = 460

// Native symbols have different names on each desktop. Keep destinations
// and the account/service accent families in one place.
type menuSymbol struct {
	gtk, windows string
	tone         string
}

var menuSymbols = map[string]menuSymbol{
	"home":            {"go-home", "\ue80f", ""},
	"store":           {"system-software-install", "\ue719", ""},
	"invite":          {"system-users", "\ue716", ""},
	"profile":         {"avatar-default", "\ue77b", ""},
	"tool:auto":       {"network-transmit-receive", "\ue839", "green"},
	"tool:launch":     {"system-run", "\ue768", "gray"},
	"identity":        {"avatar-default", "\ue77b", "indigo"},
	"devices":         {"computer", "\ue7f8", "blue"},
	"traffic":         {"utilities-system-monitor", "\ue9d9", "indigo"},
	"wallet":          {"accessories-calculator", "\ue8c7", "green"},
	"orders":          {"text-x-generic", "\ue8a5", "orange"},
	"redeem":          {"starred", "\ue734", "red"},
	"content":         {"help-browser", "\ue736", "orange"},
	"tools":           {"emblem-system", "\ue713", "gray"},
	"avatar":          {"avatar-default", "\ue77b", "indigo"},
	"emailChange":     {"mail-unread", "\ue715", "blue"},
	"password":        {"changes-prevent", "\ue72e", "gray"},
	"rewards":         {"starred", "\ue734", "blue"},
	"recipients:1":    {"system-users", "\ue716", "blue"},
	"commission":      {"view-list", "\ue8fd", "blue"},
	"withdrawals":     {"document-send", "\ue898", "blue"},
	"language":        {"preferences-desktop-locale", "\ue774", "blue"},
	"tool:theme":      {"weather-clear", "\ue790", "indigo"},
	"tool:dns":        {"network-server", "\ue968", "blue"},
	"tool:rules":      {"network-workgroup", "\ue8ab", "indigo"},
	"tool:network":    {"network-transmit-receive", "\ue839", "green"},
	"tool:lineCheck":  {"network-wired", "\ue701", "blue"},
	"tool:mediaCheck": {"media-playback-start", "\ue768", "red"},
	"noticeSettings":  {"preferences-system-notifications", "\uea8f", "red"},
	"tool:about":      {"help-about", "\ue946", "gray"},
	"history":         {"document-open-recent", "\ue81c", "green"},
}

func (r item) hasCaption() bool {
	return r.menuRow && (r.id == "identity" || strings.HasPrefix(r.id, "guide:") ||
		strings.HasPrefix(r.id, "notice:") || strings.HasPrefix(r.id, "noticeArticle:"))
}

func (r item) menuCaption() string {
	if strings.HasPrefix(r.id, "guide:") {
		return r.guideDate()
	}
	return r.value
}

func (p *page) noticeEntry(unread bool, title, subtitle, action string) {
	p.noticeButton(unread, title, action)
	row := &p.rows[len(p.rows)-1]
	row.menuRow = true
	row.value = subtitle
	p.groupServiceRows(len(p.rows) - 1)
}

// Clipboard values live on the original rows. Resolve the layout separately
// so a native button never submits "pair-left" as an invitation code.
func (p page) displayRows() []item {
	if p.section == "invite" {
		for i := 1; i < len(p.rows); i++ {
			if p.rows[i-1].id == "copy:code" && p.rows[i].id == "copy:link" {
				rows := append([]item(nil), p.rows...)
				rows[i-1].detail, rows[i].detail = "pair-left", "pair-right"
				return rows
			}
		}
	}
	return p.rows
}
