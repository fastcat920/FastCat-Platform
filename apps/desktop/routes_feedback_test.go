package main

import (
	"errors"
	"strings"
	"testing"
	"time"

	"fastcat.local/platform/api"
)

func TestSelectedLineFocusAndConnectionSummary(t *testing.T) {
	a := &app{selected: "two", page: "lines"}
	a.status.Logged = true
	a.status.Connected = true
	a.status.Line = "one"
	a.applyLines(api.Network{Lines: []api.Line{{ID: "one", Name: "First"}, {ID: "two", Name: "Last"}}, Groups: []api.Group{
		{ID: "g1", Name: "A", Lines: []string{"one"}}, {ID: "g2", Name: "B", Lines: []string{"two"}},
	}})
	p := a.lines()
	if p.focus != "choose:two" || a.expanded["g1"] || !a.expanded["g2"] || p.rows[0].text != tr("选择方式")+" · "+tr(fcFixed)+" · Last" || p.rows[1].text != tr("实际连接")+" · First" {
		t.Fatalf("wrong directory or status: %+v", p)
	}
	a.status.Recovering = true
	if next := a.lines(); next.focus != "" || strings.Contains(next.rows[1].text, tr("实际连接")) {
		t.Fatal("recovering is not connected", next)
	}
	a.expanded = nil
	a.selected = ""
	p = a.lines()
	if a.expanded["g1"] || a.expanded["g2"] || p.focus != "" || !strings.Contains(p.rows[0].text, tr(fcAuto)) {
		t.Fatal("auto should remain folded", p)
	}
}

func TestDesktopConnectionRecoveryActions(t *testing.T) {
	for _, tt := range []struct {
		code, group, focus string
		hide               bool
	}{
		{"timeout", "", "connect", false}, {"group_unreachable", "hk", "connect", false},
		{"manual_only", "", "lines", false}, {"group_empty", "hk", "lines", false},
		{"device_limit", "", "devices", false}, {"no_plan", "", "store", false},
		{"quota_exhausted", "hk", "home", true}, {"no_authorized_line", "", "home", false},
	} {
		a := &app{page: "lines", group: tt.group}
		a.status.Logged = true
		a.status.Remote.HideStore = tt.hide
		p, e := a.connectionHelp(errors.New(tt.code))
		if e != nil || !p.err || p.focus != tt.focus || a.group != tt.group || a.status.Connected {
			t.Errorf("%s: %+v, %v", tt.code, p, e)
		}
		for _, r := range p.rows {
			if tt.hide && r.id == "store" {
				t.Fatal("store hidden")
			}
		}
	}
	a := &app{page: "lines"}
	err := errors.New("unauthorized")
	if _, e := a.connectionHelp(err); e != err || a.page != "lines" {
		t.Fatal("invalid session must use login flow")
	}
}

func TestDiagnosticMetadataOnDesktop(t *testing.T) {
	a := &app{page: "tools"}
	c := checkPage{op: "toolStatus", data: checkReport{CheckedAt: 1701000123}}
	p := a.checksPage(c)
	if !strings.Contains(pageText(p), time.Unix(1701000123, 0).Format("2006-01-02 15:04")) {
		t.Fatal(pageText(p))
	}
	c.data.CheckedAt = 0
	if strings.Contains(pageText(a.checksPage(c)), "1970") {
		t.Fatal("time missing in older results must stay absent")
	}
}
