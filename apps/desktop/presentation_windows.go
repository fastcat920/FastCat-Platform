package main

import (
	"unsafe"

	"golang.org/x/sys/windows/registry"
)

func systemTextPercent() int {
	key, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Accessibility`, registry.QUERY_VALUE)
	if err != nil {
		return 100
	}
	defer key.Close()
	value, _, err := key.GetIntegerValue("TextScaleFactor")
	if err != nil {
		return 100
	}
	return textPercent(int(value))
}

func (v *winUI) sp(size int) int {
	return max(1, (size*v.dpi*textPercent(v.textScale)+4800)/9600)
}

func (v *winUI) releaseFonts() {
	for _, f := range v.fonts {
		if f != 0 {
			deleteObject.Call(f)
		}
	}
	v.fonts = nil
	for _, f := range []uintptr{v.font, v.large, v.bold, v.small, v.detailFont, v.homeFont, v.glyph} {
		if f != 0 {
			deleteObject.Call(f)
		}
	}
}

// Apply the Windows text setting once, independently of display DPI. Swap
// fonts in place so a settings change cannot reset an edit or the selection.
func (v *winUI) refreshFonts() bool {
	scale := systemTextPercent()
	if v.textScale == scale {
		return false
	}
	old := *v
	v.fonts = nil
	v.textScale = scale
	v.small = winfont(v.sp(12), 600)
	v.detailFont = winfont(v.sp(14), 400)
	v.homeFont = winfont(v.sp(16), 600)
	v.glyph = homeGlyph(v.dp(19))
	v.font = winfont(v.sp(16), 400)
	v.large = winfont(v.sp(27), 600)
	v.bold = winfont(v.sp(18), 600)
	if v.status != 0 {
		send.Call(v.status, 0x30, v.font, 1)
		send.Call(v.feedbackLabel, 0x30, v.font, 1)
	}
	for _, group := range [][]widget{v.rows, v.tabs} {
		for i := range group {
			c := &group[i]
			switch c.font {
			case old.detailFont:
				c.font = v.detailFont
			case old.homeFont:
				c.font = v.homeFont
			case old.large:
				c.font = v.large
			case old.bold:
				c.font = v.bold
			default:
				c.font = v.font
			}
			send.Call(c.hwnd, 0x30, c.font, 1)
			if c.badge != 0 {
				send.Call(c.badge, 0x30, c.font, 1)
			}
			if c.r.kind == "planText" {
				v.formatPlan(c)
			}
		}
	}
	old.releaseFonts()
	return true
}

func (v *winUI) drawCardFrames(dc uintptr) {
	if len(v.cardFrames) == 0 {
		return
	}
	saved, _, _ := gdi.NewProc("SaveDC").Call(dc)
	defer gdi.NewProc("RestoreDC").Call(dc, saved)
	for _, frame := range v.cardFrames {
		frame.top -= int32(v.pos)
		frame.bottom -= int32(v.pos)
		if v.records && !v.colors.contrast {
			roundFill(dc, frame, v.dp(48), colorRef(recordRGB("line", v.theme == "dark")))
			inset := int32(max(1, v.dp(1)))
			frame.left += inset
			frame.right -= inset
			frame.top += inset
			frame.bottom -= inset
		}
		roundFill(dc, frame, v.dp(48), v.colors.card)
		if v.colors.contrast {
			brush, _, _ := user.NewProc("GetSysColorBrush").Call(8)
			user.NewProc("FrameRect").Call(dc, uintptr(unsafe.Pointer(&frame)), brush)
		}
	}
}
