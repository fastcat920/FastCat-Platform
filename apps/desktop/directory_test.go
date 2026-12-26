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
	rows := test("")
	if rows["fold:hk"].detail != "42 ms" || !strings.Contains(rows["choose:two"].text, "1.25×") ||
		!strings.Contains(rows["choose:two"].text, tr("当前连接")) || rows["group:hk"].text == "" ||
		rows["choose:extra"].id == "" || rows["choose:jp"].id != "" {
		t.Fatalf("bad initial groups %+v", rows)
	}
	rows = test("fold:tokyo")
	if rows["choose:jp"].id == "" || rows["group:tokyo"].id != "" {
		t.Fatal("manual-only group escaped")
	}
	rows = test("fold:hk")
	if rows["choose:one"].id != "" || rows["group:hk"].id != "" || rows["fold:hk"].detail != "42 ms" {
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
