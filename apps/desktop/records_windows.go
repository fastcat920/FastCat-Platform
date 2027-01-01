package main

import (
	"strings"
	"unsafe"
)

type winRecordStyle struct {
	records bool
	fonts   map[[2]int]uintptr
}
type winRecordLayout struct {
	dpi, scale int
	box        recordBox
}

func colorRef(rgb uint32) uintptr { return uintptr(rgb&0xff00 | (rgb&0xff)<<16 | rgb>>16) }

func (v *winUI) recordFont(n recordPart) uintptr {
	if v.fonts == nil {
		v.fonts = make(map[[2]int]uintptr)
	}
	key := [2]int{n.font, n.weight}
	if v.fonts[key] == 0 {
		v.fonts[key] = winfont(v.sp(n.font), n.weight)
	}
	return v.fonts[key]
}

func (v *winUI) recordLayout(dc uintptr, c *widget, width int) int {
	if c.layout.box.width != width || c.layout.dpi != v.dpi || c.layout.scale != v.textScale {
		saved, _, _ := gdi.NewProc("SaveDC").Call(dc)
		defer gdi.NewProc("RestoreDC").Call(dc, saved)
		s := recordSizer{px: v.dp, measure: func(n recordPart, w int) (int, int) {
			selectObject.Call(dc, v.recordFont(n))
			bounds := rect{right: int32(w)}
			drawText.Call(dc, uintptr(unsafe.Pointer(wide(n.text))), ^uintptr(0), uintptr(unsafe.Pointer(&bounds)), recordTextFlags(n)|0x400)
			return min(w, int(bounds.right)), max(v.sp(n.font), int(bounds.bottom))
		}}
		c.layout = winRecordLayout{v.dpi, v.textScale, s.layout(*c.r.record, width, true)}
	}
	return c.layout.box.height
}

func recordTextFlags(n recordPart) uintptr {
	var f uintptr = 0x800 | 0x10 | 0x2000 // DT_NOPREFIX | DT_WORDBREAK | DT_EDITCONTROL
	if n.oneLine || n.fill != "" {
		f = 0x800 | 0x20 | 0x4 | 0x8000
	}
	if n.align == "end" {
		f |= 2
	} else if n.align == "center" {
		f |= 1
	}
	return f
}

func (v *winUI) drawRecord(d *powerDraw, c widget) {
	dc := d.dc
	saved, _, _ := gdi.NewProc("SaveDC").Call(dc)
	defer gdi.NewProc("RestoreDC").Call(dc, saved)
	bg := v.colors.background
	if c.r.inCard() {
		bg = v.colors.card
	}
	roundFill(dc, d.bounds, 0, bg)
	if d.state&1 != 0 && c.r.id != "" {
		bg = v.colors.track
		roundFill(dc, d.bounds, v.dp(20), bg)
	}
	gdi.NewProc("SetBkMode").Call(dc, 1)
	b := c.layout.box
	if b.width == 0 {
		return
	}
	top := int(d.bounds.top) + max(0, (int(d.bounds.bottom-d.bounds.top)-b.height)/2)
	v.drawPart(dc, b, int(d.bounds.left), top, bg, c.r.disabled || d.state&4 != 0)
	if c.r.id != "" && d.state&0x10 != 0 {
		user.NewProc("DrawFocusRect").Call(dc, uintptr(unsafe.Pointer(&d.bounds)))
	}
}

func (v *winUI) drawPart(dc uintptr, b recordBox, x, y int, bg uintptr, disabled bool) {
	x += b.x
	y += b.y
	n := b.part
	dark := v.theme == "dark"
	bounds := rect{int32(x), int32(y), int32(x + b.width), int32(y + b.height)}
	ink := colorRef(recordRGB(n.tone, dark))
	if v.colors.contrast {
		ink = v.colors.ink
	}
	if n.kind == "divider" {
		line := colorRef(recordRGB("line", dark))
		if v.colors.contrast {
			line = ink
		}
		roundFill(dc, bounds, 0, line)
		return
	}
	if n.outline != "" {
		edge := colorRef(recordRGB(yn(n.outline == "accent", "accent", "line"), dark))
		if v.colors.contrast {
			edge = ink
		}
		roundFill(dc, bounds, v.dp(n.radius*2), edge)
		pad := int32(v.dp(ynWeight(n.outline == "accent", 2, 1)))
		bounds.left += pad
		bounds.right -= pad
		bounds.top += pad
		bounds.bottom -= pad
	}
	if n.fill != "" || n.outline != "" {
		if n.fill != "" && !v.colors.contrast {
			bg = colorRef(recordFill(n.fill, dark))
		}
		roundFill(dc, bounds, v.dp(n.radius*2), bg)
	}
	if disabled && !v.colors.contrast {
		ink = uintptr(blendRGB(uint32(ink), uint32(bg), 120))
	}
	switch n.kind {
	case "text":
		// DrawText must use the same inner width as DT_CALCRECT. Otherwise
		// status pills lose the inset on whichever side the text aligns to.
		dx := min(v.dp(n.px), max(0, (b.width-1)/2))
		dy := min(v.dp(n.py), max(0, (b.height-1)/2))
		bounds = rect{int32(x + dx), int32(y + dy), int32(x + b.width - dx), int32(y + b.height - dy)}
		selectObject.Call(dc, v.recordFont(n))
		gdi.NewProc("SetTextColor").Call(dc, ink)
		drawText.Call(dc, uintptr(unsafe.Pointer(wide(n.text))), ^uintptr(0), uintptr(unsafe.Pointer(&bounds)), recordTextFlags(n))
	case "icon":
		size := min(v.dp(n.font), b.width, b.height)
		mask := recordMask(n.icon, size)
		if mask == nil {
			return
		}
		// DIB pixels have blue in the low byte. Convert from GDI COLORREF
		// before compositing the cached glyph over this specific row's fill.
		fore, back := uint32(colorRef(uint32(ink))), uint32(colorRef(uint32(bg)))
		pixels := make([]uint32, len(mask.Pix))
		for i, coverage := range mask.Pix {
			pixels[i] = blendRGB(fore, back, uint32(coverage))
		}
		info := [11]uint32{40, uint32(size), uint32(-int32(size)), 1 | 32<<16}
		gdi.NewProc("SetDIBitsToDevice").Call(dc, uintptr(x+(b.width-size)/2), uintptr(y+(b.height-size)/2), uintptr(size), uintptr(size), 0, 0, 0, uintptr(size), uintptr(unsafe.Pointer(&pixels[0])), uintptr(unsafe.Pointer(&info)), 0)
	default:
		for _, child := range b.children {
			v.drawPart(dc, child, x, y, bg, disabled)
		}
	}
}
func (v *winUI) recordPaging() {
	if v.w != nil && !v.w.pending && v.pos > 0 && v.limit-v.pos <= v.dp(12) && v.w.current.nextRecords != "" {
		v.w.send(v.w.current.nextRecords, nil)
	}
}
func (r item) footerButton() bool { return r.id == "checkout" || r.id == "tool:applyDNS" }
func (r item) recordWidth(w int, px func(int) int) int {
	switch {
	case r.detail == "record-left":
		return max(1, w-px(52))
	case r.iconAction:
		return px(44)
	case strings.HasPrefix(r.detail, "segment-"):
		return max(1, (w-px(4))/2)
	default:
		return w
	}
}
