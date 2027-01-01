//go:build linux && !android

package main

import (
	"bytes"
	"fmt"
	"image/png"
	"strings"

	"github.com/ebitengine/purego"
	"golang.org/x/sys/unix"
)

type gtkRecords struct {
	textView                    func() uintptr
	buffer, contextFor          func(uintptr) uintptr
	textSet                     func(uintptr, string, int32)
	textBounds                  func(uintptr, *gtkTextIter, *gtkTextIter)
	textValue                   func(uintptr, *gtkTextIter, *gtkTextIter, int32) *byte
	textWrap                    func(uintptr, int32)
	contextColor                func(uintptr, *[4]float32)
	recordDark                  bool
	recordsScroll, recordFooter uintptr
	glyphPNG                    map[glyphKey][]byte
}

// GtkTextIter is caller-allocated and opaque. Reserve aligned storage for
// both the 32-bit and the 64-bit GTK layouts.
type gtkTextIter [16]uint64

func (g *gtkUI) bindRecords(lib uintptr) {
	for name, target := range map[string]any{
		"gtk_text_view_new":            &g.textView,
		"gtk_text_view_get_buffer":     &g.buffer,
		"gtk_text_buffer_set_text":     &g.textSet,
		"gtk_text_buffer_get_bounds":   &g.textBounds,
		"gtk_text_buffer_get_text":     &g.textValue,
		"gtk_text_view_set_wrap_mode":  &g.textWrap,
		"gtk_widget_get_style_context": &g.contextFor,
		"gtk_style_context_get_color":  &g.contextColor,
	} {
		purego.RegisterLibFunc(target, lib, name)
	}
	g.recordsScroll = purego.NewCallback(func(adj, _ uintptr) {
		if g.w == nil || g.w.pending || g.w.current.nextRecords == "" || g.plans.scroll == 0 || g.adjustment(g.plans.scroll) != adj {
			return
		}
		pos := g.currentScroll(adj)
		if pos > 0 && g.upperScroll(adj)-g.pageSize(adj)-pos <= 12 {
			g.w.send(g.w.current.nextRecords, nil)
		}
	})
	g.glyphPNG = make(map[glyphKey][]byte)
}

func (g *gtkUI) recordColors() bool {
	if g.theme != "" {
		return g.theme == "dark"
	}
	var rgba [4]float32
	g.contextColor(g.contextFor(g.win), &rgba)
	return rgba[0]*.21+rgba[1]*.72+rgba[2]*.07 > .6
}
func (g *gtkUI) readField(id string, w uintptr) string {
	if id != "addresses" {
		return g.get(w)
	}
	b := g.buffer(w)
	var start, end gtkTextIter
	g.textBounds(b, &start, &end)
	ptr := g.textValue(b, &start, &end, 1)
	if ptr == nil {
		return ""
	}
	defer g.freeImagePath(ptr)
	return unix.BytePtrToString(ptr)
}
func (g *gtkUI) writeField(id string, w uintptr, value string) {
	if id == "addresses" {
		g.textSet(g.buffer(w), value, -1)
	} else {
		g.set(w, value)
	}
}

func recordCSS() string {
	var b strings.Builder
	b.WriteString(`
 .workspace.recordPage {padding:12px 16px 24px;}
 .workspace.recordPage .serviceCard {border:1px solid;border-radius:24px;box-shadow:none;}
 .workspace.recordPage button.recordControl {background:none;box-shadow:none;text-shadow:none;border:none;min-width:0;min-height:0;padding:0;margin:0;border-radius:12px;}
 .workspace.recordPage button.recordControl:hover {background:rgba(69,102,174,0.075);}
 .workspace.recordPage button.recordControl:active {background:rgba(69,102,174,0.16);}
 .workspace.recordPage button.recordControl:focus-visible {outline:2px solid #4566ae;outline-offset:1px;}
 .workspace.recordPage button:disabled, .workspace.recordPage button.recordControl:disabled {opacity:0.50;}
 .workspace.recordPage .segments {padding:4px;border-radius:22px;}
 .recordPage textview.form {min-height:148px;padding:12px;border-radius:14px;}
 .recordPage textview.form text {background:none;}
 .recordPage .serviceCard entry.form {padding:6px 10px;border-radius:14px;}
 .recordPage .rule {min-height:1px;}
 `)
	for _, night := range []bool{false, true} {
		sel := ".workspace.recordPage." + yn(night, "night", "day")
		ink := func(t string) uint32 { return recordRGB(t, night) }
		fmt.Fprintf(&b, "%s {background-color:#%06x;color:#%06x;} %s .serviceCard {background-color:#%06x;border-color:#%06x;color:#%06x;} %s .rule {background-color:#%06x;}", sel, ink("page"), ink(""), sel, ink("card"), ink("line"), ink(""), sel, ink("line"))
		fmt.Fprintf(&b, "%s .segments {background-color:#%06x;} %s .serviceCard entry.form,%s .serviceCard entry.form text,%s textview.form,%s textview.form text {background-color:#%06x;color:#%06x;}", sel, recordFill("muted", night), sel, sel, sel, sel, ink("card"), ink(""))
		for _, tone := range []string{"", "amount", "value", "muted", "accent", "chevron", "success", "warning", "failure", "blue", "refund", "purple", "page", "selection", "card"} {
			fmt.Fprintf(&b, "%s .ink-%s {color:#%06x;} %s .fill-%s {background-color:#%06x;}", sel, yn(tone == "", "plain", tone), ink(tone), sel, yn(tone == "", "plain", tone), recordFill(tone, night))
		}
		fmt.Fprintf(&b, "%s .edge-accent {border:2px solid #%06x;} %s .edge-border {border:1px solid #%06x;}", sel, ink("accent"), sel, ink("line"))
	}
	for _, n := range []int{6, 8, 10, 12, 14, 16, 18, 20, 24} {
		fmt.Fprintf(&b, ".recordPage .sz-%d {font-size:%.4fem;} .recordPage .curve-%d {border-radius:%dpx;} .workspace.recordPage .serviceCard.inset-%d {padding:%dpx;}", n, float64(n)/14, n, n, n, n)
	}
	fmt.Fprint(&b, ".recordPage .sz-13 {font-size:0.9286em;}")
	for _, n := range []int{400, 500, 600, 700} {
		fmt.Fprintf(&b, ".recordPage .wt-%d {font-weight:%d;}", n, n)
	}
	for _, x := range []int{0, 8, 10, 12} {
		for _, y := range []int{0, 2, 3, 4, 6, 8, 10, 12} {
			fmt.Fprintf(&b, ".recordPage .pad-%d-%d {padding:%dpx %dpx;}", x, y, y, x)
		}
	}
	return b.String()
}

func (g *gtkUI) recordWidget(n recordPart) uintptr {
	var w uintptr
	switch n.kind {
	case "divider":
		w = g.newBox(0, 0)
		g.style(w, "rule")
	case "text":
		w = g.newLabel(n.text)
		// Short status pills and numeric badges are single-line. Let the title next to them wrap.
		if n.fill == "" && !n.oneLine {
			g.wrap(w, 1)
			g.width(w, 2)
		}
		g.style(w, "ink-"+yn(n.tone == "", "plain", n.tone))
		g.style(w, fmt.Sprintf("sz-%d", n.font))
		g.style(w, fmt.Sprintf("wt-%d", n.weight))
		g.align(w, map[string]float32{"center": .5, "end": 1}[n.align])
		if n.align == "center" {
			g.justify(w, 2)
		} else if n.align == "end" {
			g.justify(w, 1)
		}
	case "icon":
		key := glyphKey{fmt.Sprintf("%s-%s-%t", n.icon, n.tone, g.recordDark), n.font}
		if g.glyphPNG[key] == nil {
			if im := recordGlyph(n.icon, n.font*2, n.tone, g.recordDark); im != nil {
				var buf bytes.Buffer
				if png.Encode(&buf, im) == nil {
					g.glyphPNG[key] = buf.Bytes()
				}
			}
		}
		w = g.newBox(0, 0)
		g.horizontal(w, 0)
		g.vertical(w, 0)
		if pic := g.imageWidget(g.glyphPNG[key], int32(n.font)); pic != 0 {
			g.halign(pic, 3)
			g.valign(pic, 3)
			g.horizontal(pic, 1)
			g.vertical(pic, 1)
			g.append(w, pic)
		}
	default:
		vertical := n.kind == "column"
		w = g.newBox(int32(ynWeight(vertical, 1, 0)), int32(n.gap))
		if n.equal {
			g.homogeneous(w, 1)
		}
		for _, c := range n.children {
			child := g.recordWidget(c)
			if !vertical {
				g.valign(child, int32(ynWeight(n.top && c.icon != "chevron_right", 1, 3)))
			} else if c.align == "" && c.fill != "" {
				g.halign(child, 1)
			}
			g.append(w, child)
		}
	}
	if n.grow {
		g.horizontal(w, 1)
	}
	if n.align != "" && !n.grow && n.minH != 36 {
		g.halign(w, map[string]int32{"center": 3, "end": 2}[n.align])
	}
	if n.fill != "" {
		g.style(w, "fill-"+n.fill)
	}
	if n.outline != "" {
		g.style(w, "edge-"+n.outline)
	}
	if n.radius > 0 {
		g.style(w, fmt.Sprintf("curve-%d", n.radius))
	}
	if n.px+n.py > 0 {
		g.style(w, fmt.Sprintf("pad-%d-%d", n.px, n.py))
	}
	if n.minW > 0 || n.minH > 0 {
		g.requestSize(w, int32(max(-1, n.minW)), int32(max(-1, n.minH)))
	}
	return w
}

func (g *gtkUI) appendRecord(parent uintptr, rows []item, i int) {
	r := rows[i]
	switch {
	case r.iconAction || r.detail == "segment-right":
		return
	case r.detail == "segment-left" && i+1 < len(rows):
		pair := g.newBox(0, 4)
		g.homogeneous(pair, 1)
		g.style(pair, "segments")
		g.button(pair, r, false)
		g.button(pair, rows[i+1], false)
		g.append(parent, pair)
	case r.detail == "record-left" && i+1 < len(rows):
		pair := g.newBox(0, 8)
		label := g.recordWidget(*r.record)
		g.horizontal(label, 1)
		g.append(pair, label)
		g.button(pair, rows[i+1], false)
		g.append(parent, pair)
	case r.kind == "button":
		g.button(parent, r, false)
	default:
		g.append(parent, g.recordWidget(*r.record))
	}
}
