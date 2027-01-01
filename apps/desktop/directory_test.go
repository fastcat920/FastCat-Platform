package main

import (
	"strings"
	"testing"

	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/client"
)

func TestDesktopDirectory(t *testing.T) {
	a := &app{page: "lines", group: "hk"}
	a.status.Logged = true
	a.status.Connected = true
	a.status.Line = "two"
	a.applyLines(api.Network{Lines: []api.Line{
		{ID: "one", Name: "香港 01", RateBP: 10000},
		{ID: "two", Name: "香港 02", RateBP: 12500},
		{ID: "jp", Name: "东京"},
		{ID: "extra", Name: "未分组"},
	}, Groups: []api.Group{
		{ID: "hk", Name: "香港", Lines: []string{"two", "one", "jp"}},
		{ID: "tokyo", Name: "日本", Lines: []string{"jp"}, ManualOnly: true, Primary: []string{"jp"}},
	}})
	a.latency = latencyReport{Lines: map[string]client.Latency{
		"one": {Status: "ok", Millis: 120}, "two": {Status: "ok", Millis: 42}, "jp": {Status: "ok", Millis: 2}}}
	test := func(action string) map[string]item {
		t.Helper()
		p := a.lines()
		if action != "" {
			next, err := a.handle(event{action: action})
			if err != nil {
				t.Fatal(err)
			}
			p = next
		}
		rows := map[string]item{}
		for _, r := range p.rows {
			if r.id == "" {
				continue
			}
			if _, ok := rows[r.id]; ok {
				t.Fatalf("duplicate %s", r.id)
			}
			rows[r.id] = r
		}
		if a.group != "hk" || a.selected != "" || a.status.Line != "two" {
			t.Fatal("view actions changed route")
		}
		return rows
	}
	if ids := a.delayTargets("group:hk"); len(ids) != 2 ||
		len(a.delayTargets("group:tokyo")) != 0 || len(a.delayTargets("choose:missing")) != 0 ||
		len(a.delayTargets("choose:one")) != 1 {
		t.Fatal("incorrect automatic probe scope", ids)
	}
	first := a.lines()
	if first.focus != "group:hk" || a.expanded["hk"] || a.expanded["tokyo"] {
		t.Fatal("group choice should be located and remain collapsed", first.focus, a.expanded)
	}
	rows := test("fold:hk")
	group := rows["group:hk"]
	if !group.routeChoice() || !group.routeSelected || group.routeCount != "2" ||
		!strings.Contains(group.routeLabel(), tr("已选择")) || !strings.Contains(group.routeLabel(), "2") ||
		rows["fold:tokyo"].routeChoice() || rows["fold:tokyo"].routeCount != "1" {
		t.Fatal("group count, selection and manual group affordances", group, rows["fold:tokyo"])
	}
	if rows["group:hk"].detail != "42 ms" || strings.Contains(rows["choose:two"].text, "1.25×") ||
		!strings.Contains(rows["choose:two"].text, tr("当前连接")) || group.foldAction() != "fold:hk" || !group.routeOpen ||
		rows["choose:extra"].id == "" || rows["choose:jp"].id != "" {
		t.Fatalf("bad initial groups %+v", rows)
	}
	rows = test("fold:tokyo")
	if rows["choose:jp"].id == "" || rows["group:tokyo"].id != "" {
		t.Fatal("manual-only group escaped")
	}
	rows = test("fold:hk")
	if rows["choose:one"].id != "" || rows["group:hk"].routeOpen || rows["group:hk"].foldAction() != "fold:hk" || rows["group:hk"].detail != "42 ms" {
		t.Fatal("collapsed group lost latency or retained children")
	}
	if rows["choose:one"].id != "" || rows["choose:jp"].id == "" {
		t.Fatal("lost disclosure state")
	}
	a.reset()
	if a.expanded != nil {
		t.Fatal("directory retained across logout")
	}
}

func TestDesktopRouteFilterAndAutomaticSample(t *testing.T) {
	a := &app{page: "lines"}
	a.status.Logged = true
	a.applyLines(api.Network{Lines: []api.Line{
		{ID: "a", Name: "Hong Kong"}, {ID: "b", Name: "Tokyo"}, {ID: "c", Name: "Singapore"},
	}, Groups: []api.Group{
		{ID: "g", Name: "Group A", Lines: []string{"a", "b"}},
		{ID: "m", Name: "Manual", ManualOnly: true, Lines: []string{"c"}},
	}})
	a.latency = latencyReport{Lines: map[string]client.Latency{
		"a": {Status: "ok", Millis: 80}, "b": {Status: "ok", Millis: 50}, "c": {Status: "ok", Millis: 10},
	}}
	row := func(p page, id string) item {
		for _, r := range p.rows {
			if r.id == id {
				return r
			}
		}
		return item{}
	}
	action := func(id, q string) page {
		t.Helper()
		p, err := a.handle(event{action: id, fields: map[string]string{"query": q}})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	if r := row(a.lines(), "choose:"); !r.routeSelected || r.detail != "50 ms" || len(a.delayTargets("choose:")) != 2 {
		t.Fatal("incorrect automatic scope", r)
	}
	p := action("route-search", " ToKYO ")
	if row(p, "choose:b").serviceCard == 0 || row(p, "choose:a").id != "" || row(p, "choose:").id != "" || row(p, "query").detail != "ToKYO" {
		t.Fatal("node filter failed")
	}
	if p = action("fold:g", ""); row(p, "choose:b").id != "" {
		t.Fatal("could not collapse search result")
	}
	if p = action("route-search", "group a"); row(p, "choose:a").id == "" || row(p, "choose:b").id == "" || row(p, "fold:m").id != "" {
		t.Fatal("group search failed")
	}
	if p = action("route-clear", ""); row(p, "choose:b").id != "" || row(p, "choose:").id == "" || a.expanded["g"] {
		t.Fatal("normal expansion state changed")
	}
	a.page = "home"
	if _, err := a.handle(event{action: "route-search"}); err == nil {
		t.Fatal("accepted stale search")
	}
}
