package main

import "unsafe"

// A single GDI layout pass is used for both measuring and drawing. Keep
// status and amount together on the trailing edge. When the title would
// have less than half the line, place the trailing block below instead.
func (v *winUI) layoutService(dc uintptr, width int, info *serviceSummary, draw, inCard bool) int {
	saved, _, _ := gdi.NewProc("SaveDC").Call(dc)
	defer gdi.NewProc("RestoreDC").Call(dc, saved)
	const textFlags = 0x800 | 0x10 // DT_NOPREFIX | DT_WORDBREAK
	measure := func(s string, font uintptr, limit int) rect {
		if s == "" {
			return rect{}
		}
		selectObject.Call(dc, font)
		r := rect{right: int32(max(1, limit))}
		drawText.Call(dc, uintptr(unsafe.Pointer(wide(s))), ^uintptr(0), uintptr(unsafe.Pointer(&r)), textFlags|0x400)
		return r
	}
	gap, pad := v.dp(6), v.dp(9)
	status := measure(info.status, v.small, max(1, width-2*pad))
	price := measure(info.value, v.bold, width)
	tagHeight, tagWidth := 0, 0
	if info.status != "" {
		tagHeight = int(status.bottom) + v.dp(8)
		tagWidth = min(width, int(status.right)+pad*2)
	}
	rightWidth := max(tagWidth, int(price.right))
	leftWidth := width
	split := rightWidth > 0 && rightWidth+2*gap > width/2
	if rightWidth > 0 && !split {
		leftWidth -= rightWidth + 2*gap
	}
	title := measure(info.title, v.bold, leftWidth)
	meta := measure(info.subtitle, v.font, leftWidth)
	leftHeight := int(title.bottom)
	if meta.bottom > 0 {
		leftHeight += gap + int(meta.bottom)
	}
	rightHeight := tagHeight
	if price.bottom > 0 {
		rightHeight += gap + int(price.bottom)
	}
	height := max(leftHeight, rightHeight)
	y1, y2 := (height-leftHeight)/2, (height-rightHeight)/2
	if split {
		y1, y2 = 0, leftHeight+gap
		height = y2 + rightHeight
	}
	if !draw {
		return height
	}

	bg, fg := v.brush, v.fg
	contrast := highContrastEnabled()
	if inCard {
		bg, fg = v.colors.staticBrush(dc, false), v.colors.ink
	}
	if bg == 0 || contrast {
		bg, _, _ = user.NewProc("GetSysColorBrush").Call(5)
		fg, _, _ = user.NewProc("GetSysColor").Call(8)
	}
	area := rect{right: int32(width), bottom: int32(height)}
	user.NewProc("FillRect").Call(dc, uintptr(unsafe.Pointer(&area)), bg)
	gdi.NewProc("SetBkMode").Call(dc, 1)
	label := func(s string, font, color uintptr, x, y, w, h int, flags uintptr) {
		if s == "" {
			return
		}
		selectObject.Call(dc, font)
		gdi.NewProc("SetTextColor").Call(dc, color)
		bounds := rect{int32(x), int32(y), int32(x + w), int32(y + h)}
		drawText.Call(dc, uintptr(unsafe.Pointer(wide(s))), ^uintptr(0), uintptr(unsafe.Pointer(&bounds)), textFlags|flags)
	}
	ink, subtle := uintptr(fcBrandRef), uintptr(0x615b54)
	if v.theme == "dark" {
		ink, subtle = 0xf7c7b0, 0xcac6c3
	}
	if contrast {
		ink, subtle = fg, fg
	}
	label(info.title, v.bold, fg, 0, y1, leftWidth, int(title.bottom), 0)
	label(info.subtitle, v.font, subtle, 0, y1+int(title.bottom)+gap, leftWidth, int(meta.bottom), 0)
	if info.status != "" {
		fill, text := uintptr(0xf2efec), uintptr(0x57534a)
		switch info.tone {
		case "success":
			fill, text = 0xeff8dd, 0x46600b
		case "warning":
			fill, text = 0xdaf0ff, 0x004f82
		case "failure":
			fill, text = 0xe3e3fc, 0x2923a1
		}
		if contrast {
			text = fg
		} else {
			brush, _, _ := gdi.NewProc("GetStockObject").Call(18)
			pen, _, _ := gdi.NewProc("GetStockObject").Call(8)
			selectObject.Call(dc, brush)
			selectObject.Call(dc, pen)
			gdi.NewProc("SetDCBrushColor").Call(dc, fill)
			gdi.NewProc("RoundRect").Call(dc, uintptr(width-tagWidth), uintptr(y2), uintptr(width), uintptr(y2+tagHeight), uintptr(tagHeight), uintptr(tagHeight))
		}
		label(info.status, v.small, text, width-tagWidth, y2+v.dp(4), tagWidth, int(status.bottom), 1)
	}
	label(info.value, v.bold, ink, 0, y2+tagHeight+gap, width, int(price.bottom), 2)
	return height
}
