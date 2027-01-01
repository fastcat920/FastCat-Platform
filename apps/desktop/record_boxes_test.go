package main

import (
	"strings"
	"testing"

	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/client"
)

func TestServiceMasks(t *testing.T) {
	if len(iconPaths()) == 0 {
		t.Fatal("service assets unavailable")
	}
	for name := range iconPaths() {
		for _, size := range []int{14, 24, 48} {
			m := recordMask(name, size)
			if m == nil || m.Rect.Dx() != size || m.Rect.Dy() != size || recordMask(name, size) != m {
				t.Fatalf("missing or uncached glyph %s at %d", name, size)
			}
			opaque := 0
			for _, v := range m.Pix {
				if v > 0 {
					opaque++
				}
			}
			if opaque == 0 || opaque == size*size {
				t.Fatalf("empty or filled glyph %s at %d", name, size)
			}
		}
	}
	if recordMask("missing", 24) != nil || recordMask("copy", 0) != nil {
		t.Fatal("invalid glyph dimensions")
	}
}

func TestServiceRecordBounds(t *testing.T) {
	defer useEnglish.Store(useEnglish.Load())
	for _, en := range []bool{false, true} {
		useEnglish.Store(en)
		o := api.Order{ID: "123", State: "pending", Number: strings.Repeat("123456789", 3), Created: 1798600000, Quote: api.Quote{PlanName: strings.Repeat("今天", 9), PlanNameEN: strings.Repeat("Family plan ", 7), Payable: 123456789, Months: 12}}
		a := app{page: "orders", orderList: orderFeed{rows: []api.Order{o}, current: o, limit: 1}, historyExpanded: true}
		a.overview.Devices = []api.Device{{ID: "desk-1", Platform: "windows", Version: "2026.12.10", Build: 829, Name: strings.Repeat("Desktop ", 5), Current: true, LastOnline: 1798600000}}
		a.overview.RemovedDevices = []api.Device{{ID: "old", Platform: "android", RemovedBy: "idle", RemovedAt: 1798600000}}
		a.dns.draft = dnsForm{DNS: "https://doh.pub/dns-query", DNSMode: "redir-host", ProxyDNS: "https://dns.alidns.com/dns-query"}
		var guides page
		guides.guideRows([]api.Article{{Kind: "guide", ID: "1", Title: "使用文档", TitleEN: strings.Repeat("User guide ", 5), Updated: 1798600000}})
		views := []page{a.orderCards(), a.orderReceipt(), a.devices(), a.dnsPage(), a.trafficPage(trafficReport{Days: []trafficDay{{Day: "2026-12-31", Up: 124 << 20, Down: 245 << 30}}}), guides}
		for _, op := range []string{"toolStatus", "lineCheck", "mediaCheck"} {
			views = append(views, a.checksPage(checkPage{op: op, data: checkReport{CheckedAt: 1798600000, Items: []client.Result{{Service: "YouTube Premium", Section: "media", Status: "uncertain", HTTP: 200, Millis: 120}}}}))
		}
		for _, width := range []int{300, 375, 520, 720} {
			for _, scale := range []int{100, 125} {
				// Vary text metrics independently of the physical display DPI.
				px := func(n int) int { return (3*n + 1) / 2 }
				s := recordSizer{px: px, measure: func(n recordPart, w int) (int, int) {
					line := px((n.font*scale + 50) / 100)
					length := 0
					for _, ch := range n.text {
						if ch > 127 {
							length += line
						} else {
							length += (line * 3) / 5
						}
					}
					lines := max(1, (length+w-1)/w)
					if n.fill != "" || n.oneLine {
						lines = 1
					}
					return min(length, w), lines * line * 5 / 4
				}}
				var check func(recordBox)
				check = func(p recordBox) {
					if p.part.kind == "icon" && iconPaths()[p.part.icon] == "" {
						t.Errorf("missing icon %q", p.part.icon)
					}
					last := 0
					for _, c := range p.children {
						if c.x < 0 || c.y < 0 || c.x+c.width > p.width || c.y+c.height > p.height {
							t.Fatalf("child outside %dx%d %s at width %d scale %d (%d %d %d %d)", p.width, p.height, p.part.label(), width, scale, c.x, c.y, c.width, c.height)
						}
						start, size := c.x, c.width
						if p.part.kind == "column" {
							start, size = c.y, c.height
						}
						if start < last {
							t.Fatalf("overlap in %q", p.part.label())
						}
						last = start + size
						check(c)
					}
				}
				for _, p := range views {
					for _, r := range p.rows {
						if r.record == nil {
							continue
						}
						w := px(width - 2*r.cardPad)
						if r.detail == "record-left" {
							w -= px(52)
						}
						b := s.layout(*r.record, w, true)
						if b.width != w || b.height < 1 {
							t.Fatalf("invalid row in %q", p.title)
						}
						if r.record.kind == "order" && width == 300 && b.part.kind != "column" {
							t.Fatal("narrow orders must move the status and total together")
						}
						check(b)
					}
				}
			}
		}
	}
}
