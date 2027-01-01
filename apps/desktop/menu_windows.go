package main

import (
	"unsafe"
)

func (r item) inCard() bool     { return r.homeCard || r.serviceCard > 0 || r.planCard > 0 }
func (r item) listButton() bool { return r.menuRow || r.routeRow() }

var symbolFill = map[string]uintptr{
	"indigo": 0xbf5859, "blue": 0xd97b29, "green": 0x5b8912,
	"orange": 0x0a6ace, "red": 0x5142ce, "gray": 0x80726c,
}

func (v *winUI) listBackdrop(d *powerDraw, inCard bool) uintptr {
	box, dc := d.bounds, d.dc
	bg, ink := v.colors.background, v.colors.ink
	if inCard {
		bg = v.colors.card
	}
	roundFill(dc, box, 0, bg)
	if d.state&1 != 0 {
		roundFill(dc, box, v.dp(24), v.colors.track)
	}
	if d.state&4 != 0 {
		ink = v.colors.secondary
	}
	if d.state&0x10 != 0 {
		user.NewProc("DrawFocusRect").Call(dc, uintptr(unsafe.Pointer(&box)))
	}
	return ink
}

// Use exactly the same width for text measurement and painting. Row height
// can grow with text scaling, translated captions and long account names.
func (v *winUI) layoutListRow(dc uintptr, width int, row widget, draw *powerDraw) int {
	saved, _, _ := gdi.NewProc("SaveDC").Call(dc)
	defer gdi.NewProc("RestoreDC").Call(dc, saved)
	r := row.r
	dp := func(n int) int32 { return int32(v.dp(n)) }
	icon, hasIcon := menuSymbols[r.id]
	start, end := dp(8), int32(width)-dp(8)
	if r.routeChoice() {
		start += dp(36)
	} else if hasIcon {
		start += dp(42)
	}
	if r.toggle != nil {
		end -= dp(54)
	} else if r.menuRow {
		end -= dp(22)
	}
	if r.detail == "unread" {
		start += dp(16)
	}
	var countWidth int32
	if r.routeCount != "" {
		countWidth = v.textBox(dc, v.small, r.routeCount, int32(width)).right + dp(14)
		end -= countWidth + dp(8)
	}
	widthLeft := max(1, end-start)
	titleEnd := end
	caption := r.menuCaption()
	if r.toggle != nil {
		caption = ""
	}
	stacked := r.hasCaption()
	if !stacked && caption != "" {
		need := v.textBox(dc, v.detailFont, caption, widthLeft)
		stacked = need.right > widthLeft/2
		if !stacked {
			titleEnd -= need.right + dp(12)
		}
	}
	title := r.noticeLabel()
	size := v.textBox(dc, row.font, title, max(1, titleEnd-start))
	height := size.bottom
	if stacked && caption != "" {
		height += dp(4) + v.textBox(dc, v.detailFont, caption, widthLeft).bottom
	}
	if draw == nil {
		return max(v.dp(r.minHeight()), int(height)+v.dp(16))
	}
	ink := v.listBackdrop(draw, r.inCard())
	mid := draw.bounds.bottom / 2
	if r.routeChoice() {
		v.drawChoiceMark(dc, mid, r.routeSelected, ink)
	}
	if r.routeCount != "" {
		h := int32(v.sp(20))
		x := min(titleEnd, start+size.right) + dp(8)
		pill := rect{x, mid - h/2, x + countWidth, mid - h/2 + h}
		fill, glyph := uintptr(fcBrandRef), uintptr(0xffffff)
		if v.colors.contrast {
			fill, glyph = ink, v.colors.card
		}
		roundFill(dc, pill, int(h), fill)
		homeText(dc, v.small, glyph, r.routeCount, pill, 0x25)
	}
	if hasIcon {
		tile := rect{dp(8), mid - dp(15), dp(38), mid + dp(15)}
		fill, white := symbolFill[icon.tone], uintptr(0xffffff)
		if v.colors.contrast {
			fill, white = ink, v.colors.background
		}
		roundFill(dc, tile, v.dp(16), fill)
		homeText(dc, v.glyph, white, icon.windows, tile, 0x25)
	}
	if r.detail == "unread" {
		dot := rect{dp(7), mid - dp(4), dp(15), mid + dp(4)}
		color := uintptr(fcAttentionRef)
		if v.colors.contrast {
			color = ink
		}
		roundFill(dc, dot, v.dp(8), color)
	}
	top := max(0, mid-height/2)
	homeText(dc, row.font, ink, title, rect{start, top, titleEnd, top + size.bottom}, 0x10)
	if caption != "" {
		if stacked {
			homeText(dc, v.detailFont, v.colors.secondary, caption, rect{start, top + size.bottom + dp(4), end, draw.bounds.bottom}, 0x10)
		} else {
			homeText(dc, v.detailFont, v.colors.secondary, caption, rect{titleEnd + dp(4), 0, end, draw.bounds.bottom}, 0x26)
		}
	}
	if r.toggle != nil {
		track := rect{end + dp(10), mid - dp(12), end + dp(54), mid + dp(12)}
		knob, fill, thumb := track.left+dp(2), v.colors.secondary, uintptr(0xffffff)
		if *r.toggle {
			knob += dp(20)
			fill = fcBrandRef
		}
		if v.colors.contrast {
			fill = ink
			thumb = v.colors.background
		}
		roundFill(dc, track, v.dp(24), fill)
		roundFill(dc, rect{knob, mid - dp(10), knob + dp(20), mid + dp(10)}, v.dp(20), thumb)
	} else if r.menuRow {
		homeText(dc, v.bold, v.colors.secondary, r.menuIndicator(), rect{end, 0, int32(width) - dp(5), draw.bounds.bottom}, 0x26)
	}
	return int(draw.bounds.bottom)
}

func (v *winUI) textBox(dc, font uintptr, text string, width int32) rect {
	box := rect{right: max(width, 1)}
	selectObject.Call(dc, font)
	drawText.Call(dc, uintptr(unsafe.Pointer(wide(text))), ^uintptr(0), uintptr(unsafe.Pointer(&box)), 0x400|0x10|0x800)
	return box
}
func (v *winUI) routeDelayWidth() int { return max(v.dp(114), v.sp(100)) }

func (v *winUI) drawDelay(d *powerDraw, text string) {
	saved, _, _ := gdi.NewProc("SaveDC").Call(d.dc)
	defer gdi.NewProc("RestoreDC").Call(d.dc, saved)
	ink := v.listBackdrop(d, true)
	if !v.colors.contrast && d.state&4 == 0 {
		switch delayTone(text) {
		case "good":
			ink = 0x51811a
			if v.theme == "dark" {
				ink = 0xa9db61
			}
		case "slow":
			ink = 0x034797
			if v.theme == "dark" {
				ink = 0x48b5ff
			}
		case "failed":
			ink = v.colors.secondary
		}
	}
	area := d.bounds
	area.right -= int32(v.dp(8))
	homeText(d.dc, v.homeFont, ink, text, area, 0x26)
}

func (v *winUI) drawChoiceMark(dc uintptr, mid int32, selected bool, ink uintptr) (uintptr, uintptr) {
	dp := func(n int) int32 { return int32(v.dp(n)) }
	check := rect{dp(8), mid - dp(11), dp(30), mid + dp(11)}
	fill, glyph := uintptr(fcBrandRef), uintptr(0xffffff)
	if v.colors.contrast {
		fill, glyph = ink, v.colors.card
	}
	if selected {
		roundFill(dc, check, v.dp(22), fill)
		homeText(dc, v.detailFont, glyph, "✓", check, 0x25)
	} else {
		roundFill(dc, check, v.dp(22), v.colors.secondary)
		check.left += dp(2)
		check.right -= dp(2)
		check.top += dp(2)
		check.bottom -= dp(2)
		roundFill(dc, check, v.dp(18), v.colors.card)
	}
	return fill, glyph
}

func (v *winUI) drawPeriod(d *powerDraw, p *periodChoice) {
	dc, box := d.dc, d.bounds
	saved, _, _ := gdi.NewProc("SaveDC").Call(dc)
	defer gdi.NewProc("RestoreDC").Call(dc, saved)
	ink := v.listBackdrop(d, true)
	dp := func(n int) int32 { return int32(v.dp(n)) }
	mid := box.bottom / 2
	fill, glyph := v.drawChoiceMark(dc, mid, p.selected, ink)
	start, end := dp(44), box.right-dp(8)
	amount := v.textBox(dc, v.homeFont, p.total, end-start)
	priceStart := max(start+(end-start)/2, end-amount.right-dp(4))
	homeText(dc, v.homeFont, ink, p.total, rect{priceStart, 0, end, box.bottom}, 0x26)
	title := rect{start, dp(4), priceStart - dp(8), mid}
	if p.discount != "" {
		w := v.textBox(dc, v.small, p.discount, box.right).right + dp(14)
		h := int32(v.sp(20))
		y := (title.bottom + title.top - h) / 2
		x := min(title.right-w, start+v.textBox(dc, v.homeFont, p.name, title.right-title.left).right+dp(8))
		if x > start+dp(24) {
			pill := rect{x, y, x + w, y + h}
			roundFill(dc, pill, int(h), fill)
			homeText(dc, v.small, glyph, p.discount, pill, 0x25)
			title.right = x - dp(5)
		}
	}
	homeText(dc, v.homeFont, ink, p.name, title, 0x24)
	caption := rect{start, mid, priceStart - dp(8), box.bottom - dp(4)}
	homeText(dc, v.detailFont, v.colors.secondary, p.caption, caption, 0x24)
	if p.original {
		y := (caption.top + caption.bottom) / 2
		w := min(caption.right-caption.left, v.textBox(dc, v.detailFont, p.caption, box.right).right)
		roundFill(dc, rect{start, y, start + w, y + dp(1)}, 0, v.colors.secondary)
	}
}
