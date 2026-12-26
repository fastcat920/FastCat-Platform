package main

import (
	"testing"
	"time"
)

func TestFocusCoalesces(t *testing.T) {
	w := &window{in: make(chan event, 2), out: make(chan page, 1), pending: true, next: time.Now().Add(time.Hour)}
	w.focus(true)
	if w.resume {
		t.Fatal("startup already refreshes overview")
	}
	w.focus(false)
	w.focus(true)
	w.focus(true)
	if !w.resume || !w.tick() || len(w.in) > 0 || w.queued != nil {
		t.Fatal("changed pending event")
	}
	w.pending = false
	if !w.tick() || len(w.in) != 1 {
		t.Fatal("missed activation")
	}
	got := <-w.in
	if got.action != "@networkSync" || got.fields["force"] != "true" {
		t.Fatal("missing forced foreground refresh")
	}
	w.out <- page{keep: true}
	if !w.tick() || len(w.in) != 0 || w.resume {
		t.Fatal("duplicate poll")
	}
	w.focus(false)
	w.nextLines = time.Now().Add(-time.Second)
	if !w.tick() || len(w.in) != 0 {
		t.Fatal("polled an inactive window")
	}
}

type routeTestUI struct {
	ui
	replacements int
	progress     int
	busy         bool
}

func (v *routeTestUI) running(b bool) { v.busy = b }
func (v *routeTestUI) display(p page) {
	if !p.keep {
		v.replacements++
	}
	if p.delays != nil {
		v.progress++
	}
}

func TestRouteLatencyKeepsClick(t *testing.T) {
	v := &routeTestUI{}
	w := &window{ui: v, in: make(chan event, 2), out: make(chan page, 1),
		current: page{section: "lines", measuring: true, rows: []item{
			{kind: "button", id: "latency", text: retryText(true)},
			{kind: "button", id: "choose:a", detail: "…"},
			{kind: "button", id: "choose:b", detail: "…"},
		}}}
	if !w.tick() || len(w.in) != 1 || (<-w.in).action != "@latency" || v.busy {
		t.Fatal("progress read blocked route selection")
	}
	w.send("choose:b", nil)
	w.out <- page{keep: true, delays: map[string]string{"choose:b": "23 ms", "choose:a": "9 ms"}}
	if !w.tick() || w.current.measuring || w.current.rows[0].text != retryText(false) ||
		w.current.rows[1].detail != "9 ms" || w.current.rows[2].detail != "23 ms" ||
		v.progress != 1 || v.replacements != 0 {
		t.Fatal("progress replaced the list or misassigned latency")
	}
	if len(w.in) != 1 || (<-w.in).action != "choose:b" || w.queued != nil || !v.busy {
		t.Fatal("route click lost or replayed during progress")
	}
}
