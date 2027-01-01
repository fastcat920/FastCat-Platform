package main

import "unsafe"

func highContrastEnabled() bool {
	var info struct {
		size, flags uint32
		scheme      uintptr
	}
	info.size = uint32(unsafe.Sizeof(info))
	ok, _, _ := user.NewProc("SystemParametersInfoW").Call(0x42, uintptr(info.size), uintptr(unsafe.Pointer(&info)), 0) // SPI_GETHIGHCONTRAST
	return ok != 0 && info.flags&1 != 0
}

// Retain a native BUTTON for tab order, accessibility and keyboard input.
// System high contrast takes precedence over the app palette.
func (v *winUI) drawAction(d *powerDraw, row widget) {
	dc, box := d.dc, d.bounds
	saved, _, _ := gdi.NewProc("SaveDC").Call(dc)
	defer gdi.NewProc("RestoreDC").Call(dc, saved)
	pressed, disabled := d.state&1 != 0, d.state&4 != 0
	var fill, ink uintptr
	highContrast := highContrastEnabled()
	if highContrast {
		flags, color := uintptr(0x10), uintptr(18)
		if pressed {
			flags |= 0x200
		}
		if disabled {
			flags |= 0x100
			color = 17
		}
		user.NewProc("DrawFrameControl").Call(dc, uintptr(unsafe.Pointer(&box)), 4, flags)
		ink, _, _ = user.NewProc("GetSysColor").Call(color)
	} else {
		bg := v.brush
		if row.r.inCard() {
			bg = v.colors.staticBrush(dc, false)
		}
		if bg == 0 {
			bg, _, _ = user.NewProc("GetSysColorBrush").Call(5)
		}
		user.NewProc("FillRect").Call(dc, uintptr(unsafe.Pointer(&box)), bg)
		dark := v.theme == "dark"
		switch {
		case disabled:
			fill, ink = 0xece6e2, 0x776253
			if dark {
				fill, ink = 0x3c2d24, 0xc4b8ab
			}
		case row.r.destructive():
			fill, ink = 0xedeafc, 0x3319ab
			if dark {
				fill, ink = 0x332439, 0xaca8ff
			}
		case row.r.kind == "primary":
			fill, ink = fcBrandRef, 0xffffff
		default:
			fill, ink = 0xfcefe8, 0x8e4e30
			if dark {
				fill, ink = 0x513622, 0xffdac8
			}
		}
		if pressed && !disabled {
			fill = (fill&0xfefefe)>>1 + (fill&0xfcfcfc)>>2 + (fill&0xf8f8f8)>>3
		}
		brush, _, _ := gdi.NewProc("GetStockObject").Call(18) // DC_BRUSH
		pen, _, _ := gdi.NewProc("GetStockObject").Call(8)    // NULL_PEN
		selectObject.Call(dc, brush)
		selectObject.Call(dc, pen)
		gdi.NewProc("SetDCBrushColor").Call(dc, fill)
		diameter := uintptr(box.bottom - box.top)
		gdi.NewProc("RoundRect").Call(dc, uintptr(box.left), uintptr(box.top), uintptr(box.right), uintptr(box.bottom), diameter, diameter)
	}
	if d.state&0x10 != 0 {
		focus := box
		user.NewProc("InflateRect").Call(uintptr(unsafe.Pointer(&focus)), uintptr(-v.dp(8)), uintptr(-v.dp(4)))
		user.NewProc("DrawFocusRect").Call(dc, uintptr(unsafe.Pointer(&focus)))
	}
	if row.r.id == "chat-photo" {
		v.drawPhotoIcon(dc, box, ink)
		return
	}
	selectObject.Call(dc, row.font)
	gdi.NewProc("SetBkMode").Call(dc, 1)
	gdi.NewProc("SetTextColor").Call(dc, ink)
	box.left += int32(v.dp(12))
	box.right -= int32(v.dp(12))
	if row.r.detail == "unread" {
		// Reserve the same leading space used by the text measurement.
		color := uintptr(fcAttentionRef)
		if highContrast || disabled {
			color = ink
		}
		dot := int32(v.dp(8))
		middle := (box.top + box.bottom - dot) / 2
		brush, _, _ := gdi.NewProc("CreateSolidBrush").Call(color)
		prev, _, _ := selectObject.Call(dc, brush)
		noPen, _, _ := gdi.NewProc("GetStockObject").Call(8)
		oldPen, _, _ := selectObject.Call(dc, noPen)
		gdi.NewProc("Ellipse").Call(dc, uintptr(box.left), uintptr(middle), uintptr(box.left+dot), uintptr(middle+dot))
		selectObject.Call(dc, oldPen)
		selectObject.Call(dc, prev)
		deleteObject.Call(brush)
		box.left += int32(v.dp(16))
	}
	measure := box
	const textFlags = 0x01 | 0x10 | 0x800 // DT_CENTER | DT_WORDBREAK | DT_NOPREFIX
	text := wide(row.r.noticeLabel())
	drawText.Call(dc, uintptr(unsafe.Pointer(text)), ^uintptr(0), uintptr(unsafe.Pointer(&measure)), textFlags|0x400)
	box.top += max(0, ((box.bottom-box.top)-(measure.bottom-measure.top))/2)
	if pressed {
		box.top += int32(v.dp(1))
	}
	drawText.Call(dc, uintptr(unsafe.Pointer(text)), ^uintptr(0), uintptr(unsafe.Pointer(&box)), textFlags)
}
