package main

import (
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

func (v *winUI) chatText() string {
	for _, c := range v.rows {
		if c.r.kind == "entry" && c.r.id == "text" {
			return readControl(c.hwnd)
		}
	}
	return ""
}

// OPENFILENAMEW. Use the system dialog, never change process working directory.
type photoDialog struct {
	size                           uint32
	owner, instance                uintptr
	filter, custom                 *uint16
	customSize, filterIndex        uint32
	file                           *uint16
	fileSize                       uint32
	fileTitle                      *uint16
	titleSize                      uint32
	initialDir, title              *uint16
	flags                          uint32
	offset, extension              uint16
	suffix                         *uint16
	data, hook, template, reserved uintptr
	reservedSize, flagsEx          uint32
}

func (v *winUI) openPhoto() {
	p := v.w.current
	if p.section != "support" {
		return
	}
	filter := utf16.Encode([]rune("PNG / JPEG\x00*.png;*.jpg;*.jpeg\x00\x00"))
	path := make([]uint16, 32768)
	q := photoDialog{owner: v.window, filter: &filter[0], filterIndex: 1, file: &path[0], fileSize: uint32(len(path)),
		flags: 0x80000 | 0x1000 | 0x800 | 8 | 4, title: wide(tr("添加图片"))}
	q.size = uint32(unsafe.Sizeof(q))
	ok, _, _ := windows.NewLazySystemDLL("comdlg32.dll").NewProc("GetOpenFileNameW").Call(uintptr(unsafe.Pointer(&q)))
	if ok == 0 || v.w.closing || v.w.current.section != "support" || v.w.current.chat.Thread != p.chat.Thread || v.w.current.chatRound != p.chatRound {
		return
	}
	for _, c := range v.rows {
		if c.r.kind == "entry" && c.r.id == "file" {
			winText(c.hwnd, windows.UTF16ToString(path))
			break
		}
	}
}

func (v *winUI) drawPhotoIcon(dc uintptr, box rect, ink uintptr) {
	saved, _, _ := gdi.NewProc("SaveDC").Call(dc)
	pen, _, _ := gdi.NewProc("CreatePen").Call(0, uintptr(v.dp(2)), ink)
	defer deleteObject.Call(pen)
	defer gdi.NewProc("RestoreDC").Call(dc, saved)
	hollow, _, _ := gdi.NewProc("GetStockObject").Call(5)
	selectObject.Call(dc, pen)
	selectObject.Call(dc, hollow)
	x, y := int((box.left+box.right)/2), int((box.top+box.bottom)/2)
	// dp rounds a distance. Use positive magnitudes on both sides of the center.
	offset := func(n int) int {
		if n < 0 {
			return -v.dp(-n)
		}
		return v.dp(n)
	}
	dx := func(n int) uintptr { return uintptr(x + offset(n)) }
	dy := func(n int) uintptr { return uintptr(y + offset(n)) }
	gdi.NewProc("RoundRect").Call(dc, dx(-11), dy(-9), dx(11), dy(10), uintptr(v.dp(6)), uintptr(v.dp(6)))
	gdi.NewProc("Ellipse").Call(dc, dx(-6), dy(-6), dx(-2), dy(-2))
	pts := [...]point{{int32(dx(-10)), int32(dy(6))}, {int32(dx(-5)), int32(dy(1))}, {int32(dx(-1)), int32(dy(5))}, {int32(dx(5)), int32(dy(-1))}, {int32(dx(10)), int32(dy(4))}}
	gdi.NewProc("Polyline").Call(dc, uintptr(unsafe.Pointer(&pts[0])), uintptr(len(pts)))
}

func chatTextWidth(width int, dp func(int) int) int { return max(1, width-width/6-dp(40)) }

func (v *winUI) drawChatBubble(d *powerDraw, row widget) {
	dc, bounds := d.dc, d.bounds
	saved, _, _ := gdi.NewProc("SaveDC").Call(dc)
	defer gdi.NewProc("RestoreDC").Call(dc, saved)
	bg := v.brush
	if bg == 0 {
		bg, _, _ = user.NewProc("GetSysColorBrush").Call(5)
	}
	user.NewProc("FillRect").Call(dc, uintptr(unsafe.Pointer(&bounds)), bg)
	selectObject.Call(dc, row.font)
	gdi.NewProc("SetBkMode").Call(dc, 1)
	flags := uintptr(0x10 | 0x800 | 0x2000) // word break, literal ampersands, edit control
	value := wide(row.r.text)
	maxWidth := int32(chatTextWidth(int(bounds.right-bounds.left), v.dp))
	measure := rect{right: maxWidth}
	drawText.Call(dc, uintptr(unsafe.Pointer(value)), ^uintptr(0), uintptr(unsafe.Pointer(&measure)), flags|0x400)
	gap, tip := int32(v.dp(12)), int32(v.dp(8))
	body := bounds
	size := min(maxWidth, max(measure.right, int32(v.dp(12)))) + 2*gap
	own := row.r.detail == "outgoing"
	fill, ink := uintptr(0xf1eeea), uintptr(0x30261f)
	if v.theme == "dark" {
		fill, ink = 0x40342d, 0xffffff
	}
	if own {
		body.right -= tip
		body.left = body.right - size
		fill, ink = fcBrandRef, 0xffffff
	} else {
		body.left += tip
		body.right = body.left + size
	}
	if highContrastEnabled() {
		fill, _, _ = user.NewProc("GetSysColor").Call(15)
		ink, _, _ = user.NewProc("GetSysColor").Call(18)
	}
	brush, _, _ := gdi.NewProc("GetStockObject").Call(18)
	pen, _, _ := gdi.NewProc("GetStockObject").Call(8)
	selectObject.Call(dc, brush)
	selectObject.Call(dc, pen)
	gdi.NewProc("SetDCBrushColor").Call(dc, fill)
	r := uintptr(v.dp(22))
	gdi.NewProc("RoundRect").Call(dc, uintptr(body.left), uintptr(body.top), uintptr(body.right), uintptr(body.bottom), r, r)
	if row.r.bubbleTail {
		edge, sign := body.left, int32(-1)
		if own {
			edge, sign = body.right, 1
		}
		pts := [...]point{{edge - sign*tip, body.bottom - 2*tip}, {edge + sign*tip, body.bottom - 1}, {edge - sign*tip, body.bottom - tip/3}}
		gdi.NewProc("Polygon").Call(dc, uintptr(unsafe.Pointer(&pts[0])), 3)
	}
	gdi.NewProc("SetTextColor").Call(dc, ink)
	body.left += gap
	body.right -= gap
	body.top += int32(v.dp(8))
	drawText.Call(dc, uintptr(unsafe.Pointer(value)), ^uintptr(0), uintptr(unsafe.Pointer(&body)), flags)
}
