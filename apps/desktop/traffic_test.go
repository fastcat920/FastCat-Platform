package main

import (
	"strings"
	"testing"

	"fastcat.local/platform/api"
)

func pageText(p page) string {
	var text []string
	for _, row := range p.rows {
		text = append(text, row.text, row.value)
	}
	return strings.Join(text, " ")
}

func TestTrafficPage(t *testing.T) {
	a := app{page: "traffic"}
	if !strings.Contains(pageText(a.trafficPage(trafficReport{})), serviceText("暂无流量记录")) {
		t.Fatal("missing empty state")
	}
	p := a.trafficPage(trafficReport{Days: []trafficDay{{Day: "2026-12-29", Up: 15, Down: 4, Billed: 87}, {Day: "2026-12-30", Up: 12, Down: 1536, Billed: 3096}}})
	text := pageText(p)
	for _, part := range []string{"12.0 B", "1.50 KB", "1.51 KB", "19.0 B", tr("总计"), tr("仅显示近一个月的流量明细")} {
		if !strings.Contains(text, part) {
			t.Fatalf("missing %s in %s", part, text)
		}
	}
	if strings.Contains(text, "87.0 B") || p.tab() != "profile" || strings.Index(text, "2026-12-30") >= strings.Index(text, "2026-12-29") {
		t.Fatal(text)
	}
	p = a.trafficPage(trafficReport{Days: make([]trafficDay, 21)})
	for _, n := range []int{10, 20, 21} {
		if a.trafficList.limit != n || (p.nextRecords == "") != (n == 21) {
			t.Fatalf("%d: %v", n, p.nextRecords)
		}
		if n < 21 {
			p = a.moreTraffic()
		}
	}
}
func TestGuideRows(t *testing.T) {
	var p page
	p.guideRows(nil)
	if !strings.Contains(pageText(p), serviceText("暂无文档")) {
		t.Fatal("empty directory")
	}
	p = page{}
	p.guideRows([]api.Article{{Kind: "guide", ID: "1", Category: "General", Title: "First", Updated: 1700000000}, {Kind: "news", ID: "2", Category: "General"}, {Kind: "guide", ID: "3", Title: "Other"}, {Kind: "guide", ID: "4", Category: "General", Title: "Last"}})
	var ids []string
	for _, r := range p.rows {
		if strings.HasPrefix(r.id, "guide:") {
			ids = append(ids, r.id)
		}
		if r.id == "guide:1" && !strings.Contains(r.text, serviceTime(1700000000)) {
			t.Fatal(r.text)
		}
		if r.id == "guide-search" || r.id == "query" {
			t.Fatal("old search field")
		}
	}
	if strings.Join(ids, ",") != "guide:1,guide:4,guide:3" {
		t.Fatal(ids)
	}
	var a app
	body := a.guidePage(api.Article{ID: "4", Title: "sample", Body: "<h2>Hello</h2><p>text</p>"})
	if !strings.Contains(pageText(body), "Hello") || strings.Contains(pageText(body), "<h2>") || body.shortcut.id != "content" {
		t.Fatal(pageText(body))
	}
}
