package main

// Win32 owns event dispatch, text input, accessibility, keyboard traversal,
// focus and painting. Network calls only run on the application worker.
import (
	"bytes"
	"errors"
	"golang.org/x/sys/windows"
	"image"
	"image/color"
	_ "image/jpeg"
	_ "image/png"
	"strconv"
	"strings"
	"unsafe"
)

var user = windows.NewLazySystemDLL("user32.dll")
var gdi = windows.NewLazySystemDLL("gdi32.dll")
var kernel = windows.NewLazySystemDLL("kernel32.dll")
var createWindow = user.NewProc("CreateWindowExW")
var send = user.NewProc("SendMessageW")
var moveWindow = user.NewProc("MoveWindow")
var defWindow = user.NewProc("DefWindowProcW")
var setText = user.NewProc("SetWindowTextW")
var destroy = user.NewProc("DestroyWindow")
var deleteObject = gdi.NewProc("DeleteObject")
var enable = user.NewProc("EnableWindow")
var getRect = user.NewProc("GetClientRect")
var getDC = user.NewProc("GetDC")
var releaseDC = user.NewProc("ReleaseDC")
var selectObject = gdi.NewProc("SelectObject")
var drawText = user.NewProc("DrawTextW")
var setScroll = user.NewProc("SetScrollInfo")
var getScroll = user.NewProc("GetScrollInfo")

type point struct{ x, y int32 }
type rect struct{ left, top, right, bottom int32 }
type msg struct {
	wnd     uintptr
	message uint32
	w, l    uintptr
	at      uint32
	pt      point
	private uint32
}
type scrollInfo struct {
	size, mask uint32
	min, max   int32
	page       uint32
	pos, track int32
}
type class struct {
	style                              uint32
	wndproc                            uintptr
	clsExtra, winExtra                 int32
	instance, icon, cursor, background uintptr
	menu, name                         *uint16
}
type widget struct {
	badge        uintptr
	hwnd         uintptr
	r            item
	y, h         int
	font, bitmap uintptr
}
type winUI struct {
	owner, window, body, status uintptr
	font, large, bold           uintptr
	dpi                         int
	w                           *window
	tabs, rows                  []widget
	limit, pos                  int
}

func wide(s string) *uint16   { return windows.StringToUTF16Ptr(strings.ReplaceAll(s, "\x00", "")) }
func (v *winUI) dp(x int) int { return (x*v.dpi + 48) / 96 }
func winfont(size, weight int) uintptr {
	font, _, _ := gdi.NewProc("CreateFontW").Call(uintptr(-size), 0, 0, 0, uintptr(weight), 0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(wide("Microsoft YaHei UI"))))
	return font
}
func create(ex uintptr, kind, text string, style, parent, id, owner uintptr) uintptr {
	hwnd, _, _ := createWindow.Call(ex, uintptr(unsafe.Pointer(wide(kind))), uintptr(unsafe.Pointer(wide(text))), style, 0, 0, 1, 1, parent, id, owner, 0)
	return hwnd
}
func move(hwnd uintptr, x, y, width, height int) {
	moveWindow.Call(hwnd, uintptr(x), uintptr(y), uintptr(max(width, 1)), uintptr(max(height, 1)), 1)
}
func winText(hwnd uintptr, s string) { setText.Call(hwnd, uintptr(unsafe.Pointer(wide(s)))) }
func readControl(hwnd uintptr) string {
	n, _, _ := user.NewProc("GetWindowTextLengthW").Call(hwnd)
	if n > 65536 {
		return ""
	}
	b := make([]uint16, n+1)
	user.NewProc("GetWindowTextW").Call(hwnd, uintptr(unsafe.Pointer(&b[0])), n+1)
	return windows.UTF16ToString(b)
}
func (v *winUI) picture(data []byte, logo bool) (handle uintptr, width, height int) {
	if len(data) == 0 || len(data) > 1<<20 {
		return
	}
	cfg, _, e := image.DecodeConfig(bytes.NewReader(data))
	if e != nil || cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > 12<<20 {
		return
	}
	im, _, e := image.Decode(bytes.NewReader(data))
	if e != nil {
		return
	}
	scale := min(float64(v.dp(320))/float64(cfg.Width), float64(v.dp(280))/float64(cfg.Height), 1.0)
	if logo {
		scale = float64(v.dp(76)) / float64(cfg.Width)
	}
	width = max(1, int(scale*float64(cfg.Width)))
	height = max(1, int(scale*float64(cfg.Height)))
	pixels := make([]byte, width*height*4)
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			c := color.RGBAModel.Convert(im.At(x*cfg.Width/width, y*cfg.Height/height)).(color.RGBA)
			off := (y*width + x) * 4
			pixels[off], pixels[off+1], pixels[off+2], pixels[off+3] = c.B+(255-c.A), c.G+(255-c.A), c.R+(255-c.A), 255
		}
	}
	handle, _, _ = gdi.NewProc("CreateBitmap").Call(uintptr(width), uintptr(height), 1, 32, uintptr(unsafe.Pointer(&pixels[0])))
	return
}
func (v *winUI) make(r item, id int) widget {
	kind := "STATIC"
	style := uintptr(0x50000000)
	parent := v.body
	var ex uintptr
	ctrl := widget{r: r, font: v.font}
	switch r.kind {
	case "title":
		ctrl.font = v.large
	case "heading":
		ctrl.font = v.bold
	case "nav", "button", "primary":
		if r.hasDelay() {
			ctrl.badge = create(0, "STATIC", r.detail, style|2|0x200|0x80, parent, 0, v.owner)
			send.Call(ctrl.badge, 0x30, ctrl.font, 1)
		}
		kind = "BUTTON"
		style |= 0x10000 | 0x4000 | 0x2000
		if r.kind == "primary" {
			style |= 1
			ctrl.font = v.bold
		}
		if r.kind == "nav" {
			parent = v.window
		}
	case "progress":
		kind = "msctls_progress32"
	case "referral":
		if r.detail != "" {
			r.text += "\r\n" + r.detail
		}
		ctrl.r.text = r.text
		ctrl.badge = create(0, "STATIC", yn(r.id == "valid", tr("有效邀请"), tr("待首购")), style|2|0x200|0x80, parent, 0, v.owner)
		send.Call(ctrl.badge, 0x30, ctrl.font, 1)
	case "receipt":
		kind = "EDIT"
		// Selectable, read-only receipt. Never include it in submitted fields.
		style |= 0x10000 | 0x80 | 0x800
	case "entry", "password":
		kind = "EDIT"
		ex = 0x200
		style |= 0x10000 | 0x80
		if r.kind == "password" {
			style |= 0x20
		}
		r.text = ""
	case "image":
		style |= 0x0e | 0x200
		ctrl.bitmap, _, ctrl.h = v.picture(r.image, r.detail == "brand")
	}
	if kind == "STATIC" && r.kind != "image" {
		style |= 0x80
	}
	ctrl.hwnd = create(ex, kind, r.text, style, parent, uintptr(id), v.owner)
	send.Call(ctrl.hwnd, 0x30, ctrl.font, 1)
	if r.kind == "progress" {
		pct, _ := strconv.Atoi(r.detail)
		send.Call(ctrl.hwnd, 0x402, uintptr(pct), 0)
	}
	if ctrl.bitmap != 0 {
		send.Call(ctrl.hwnd, 0x172, 0, ctrl.bitmap)
	}
	if kind == "EDIT" {
		send.Call(ctrl.hwnd, 0xC5, 6000, 0)
		send.Call(ctrl.hwnd, 0xD3, 3, uintptr(v.dp(9)|v.dp(9)<<16))
	}
	return ctrl
}
func (v *winUI) clear() {
	for _, group := range [][]widget{v.tabs, v.rows} {
		for _, c := range group {
			if c.badge != 0 {
				destroy.Call(c.badge)
			}
			destroy.Call(c.hwnd)
			if c.bitmap != 0 {
				deleteObject.Call(c.bitmap)
			}
		}
	}
	v.tabs = nil
	v.rows = nil
}
func (v *winUI) display(p page) {
	if p.delays != nil {
		for i := range v.rows {
			c := &v.rows[i]
			if value, ok := p.delays[c.r.id]; ok && c.badge != 0 && value != c.r.detail {
				c.r.detail = value
				winText(c.badge, value)
			}
			if c.r.id == "latency" {
				c.r.text = retryText(p.measuring)
				winText(c.hwnd, c.r.text)
				enable.Call(c.hwnd, map[bool]uintptr{true: 0, false: 1}[p.measuring])
			}
		}
		return
	}
	winText(v.status, p.notice)
	if p.keep {
		return
	}
	draft := map[string]string{}
	var active string
	var start, end uint32
	if p.relabel {
		previous, _, _ := user.NewProc("GetFocus").Call()
		for _, c := range v.rows {
			if c.r.kind == "password" || c.r.kind == "entry" {
				draft[c.r.id] = readControl(c.hwnd)
				if p.section == "support" && previous == c.hwnd {
					active = c.r.id
					send.Call(c.hwnd, 0xb0, uintptr(unsafe.Pointer(&start)), uintptr(unsafe.Pointer(&end))) // EM_GETSEL
				}
			}
		}
	}
	send.Call(v.window, 11, 0, 0)
	v.clear()
	if p.focus == "" && active == "" {
		v.pos = 0
	}
	for i, r := range p.tabs {
		if p.tab() == r.id {
			r.text = "●   " + r.text
		}
		v.tabs = append(v.tabs, v.make(r, 100+i))
	}
	add := func(r item) { v.rows = append(v.rows, v.make(r, 1000+len(v.rows))) }
	add(item{kind: "title", text: p.title})
	if p.shortcut.id != "" {
		add(p.shortcut)
	}
	var focus uintptr
	for _, r := range p.rows {
		if r.kind == "entry" || r.kind == "password" {
			add(item{kind: "note", text: r.text})
		}
		add(r)
		if p.focus != "" && r.id == p.focus || active != "" && r.id == active {
			focus = v.rows[len(v.rows)-1].hwnd
		}
		if r.id == "latency" && p.measuring {
			enable.Call(v.rows[len(v.rows)-1].hwnd, 0)
		}
		if value, ok := draft[r.id]; ok {
			winText(v.rows[len(v.rows)-1].hwnd, value)
		}
		if focus == 0 && (r.kind == "entry" || r.kind == "password") {
			focus = v.rows[len(v.rows)-1].hwnd
		}
	}
	v.layout()
	send.Call(v.window, 11, 1, 0)
	user.NewProc("RedrawWindow").Call(v.window, 0, 0, 0x0185)
	if focus != 0 {
		user.NewProc("SetFocus").Call(focus)
		if active != "" {
			send.Call(focus, 0xb1, uintptr(start), uintptr(end)) // EM_SETSEL
		}
	}
}
func (v *winUI) layout() {
	if v.body == 0 {
		return
	}
	var r rect
	getRect.Call(v.window, uintptr(unsafe.Pointer(&r)))
	ww, hh := int(r.right), int(r.bottom)
	if ww < 1 || hh < 1 {
		return
	}
	side := 0
	if len(v.tabs) > 0 {
		side = v.dp(153)
		for i, c := range v.tabs {
			move(c.hwnd, v.dp(12), v.dp(26+i*53), side-v.dp(24), v.dp(44))
		}
	}
	move(v.status, side+v.dp(18), v.dp(9), ww-side-v.dp(32), v.dp(27))
	view := max(hh-v.dp(39), 1)
	move(v.body, side, v.dp(39), ww-side, view)
	width := max(ww-side-v.dp(74), 1)
	// Keep the connection controls and route options visible together on wide windows.
	split := -1
	gap := v.dp(32)
	if width >= v.dp(800) {
		for i, row := range v.rows {
			if (row.r.id == "lines" || (row.r.kind == "heading" && row.r.text == tr("帮助与设置"))) && i > 0 {
				split = i
				break
			}
		}
	}
	if split >= 0 {
		width = min(width, v.dp(1080))
	} else {
		width = min(width, v.dp(640))
	}
	x := (ww - side - width - v.dp(20)) / 2
	if split >= 0 {
		width = (width - gap) / 2
	}
	dc, _, _ := getDC.Call(v.body)
	firstHeight := 0
	y := v.dp(8)
	for i := range v.rows {
		c := &v.rows[i]
		if i == split {
			firstHeight, y = y, v.dp(8)
		}
		c.y = y
		switch c.r.kind {
		case "progress":
			c.h = v.dp(9)
		case "entry", "password", "receipt":
			c.h = v.dp(33)
		case "image":
			c.h = max(c.h, v.dp(2))
		default:
			limit := width
			if c.badge != 0 {
				limit = max(1, limit-v.dp(122))
			}
			button := c.r.kind == "button" || c.r.kind == "primary"
			if button {
				limit = max(1, limit-v.dp(25))
			}
			calc := rect{right: int32(limit)}
			prev, _, _ := selectObject.Call(dc, c.font)
			drawText.Call(dc, uintptr(unsafe.Pointer(wide(c.r.text))), ^uintptr(0), uintptr(unsafe.Pointer(&calc)), 0x400|0x10|0x800)
			selectObject.Call(dc, prev)
			c.h = max(v.dp(23), int(calc.bottom)+v.dp(5))
			if button {
				c.h = max(v.dp(43), c.h+v.dp(12))
				if c.r.kind == "primary" {
					c.h += v.dp(8)
				}
			}
		}
		if i == 1 && width >= v.dp(350) && c.r.topAction() {
			c.y = v.rows[0].y
			y = max(y, c.y+c.h+v.dp(11))
		} else {
			y += c.h + v.dp(11)
		}
	}
	releaseDC.Call(v.body, dc)
	y = max(y, firstHeight)
	v.limit = max(0, y-view)
	v.pos = max(0, min(v.pos, v.limit))
	si := scrollInfo{mask: 7, max: int32(y - 1), page: uint32(view), pos: int32(v.pos)}
	si.size = uint32(unsafe.Sizeof(si))
	setScroll.Call(v.body, 1, uintptr(unsafe.Pointer(&si)), 1)
	for i, c := range v.rows {
		if i == split {
			x += width + gap
		}
		if i == 1 && width >= v.dp(350) && c.r.topAction() {
			move(c.hwnd, x+width-v.dp(170), c.y-v.pos, v.dp(170), c.h)
		} else if i == 0 && width >= v.dp(350) && len(v.rows) > 1 && v.rows[1].r.topAction() {
			move(c.hwnd, x, c.y-v.pos, width-v.dp(178), c.h)
		} else if c.badge != 0 {
			move(c.hwnd, x, c.y-v.pos, max(1, width-v.dp(122)), c.h)
			move(c.badge, x+width-v.dp(114), c.y-v.pos, v.dp(114), c.h)
		} else {
			move(c.hwnd, x, c.y-v.pos, width, c.h)
		}
	}
}
func (v *winUI) running(on bool) {
	if on {
		winText(v.status, tr("正在处理…"))
	} else {
		winText(v.status, "")
	}
	enable.Call(v.body, uintptr(map[bool]int{true: 0, false: 1}[on]))
}
func (v *winUI) command(handle uintptr) {
	fields := map[string]string{}
	id := ""
	for _, c := range v.rows {
		if c.r.kind == "password" || c.r.kind == "entry" {
			fields[c.r.id] = readControl(c.hwnd)
		}
		if c.hwnd == handle && (c.r.kind == "button" || c.r.kind == "primary") {
			id = c.r.id
		}
	}
	for _, c := range v.tabs {
		if c.hwnd == handle {
			id = c.r.id
		}
	}
	if id != "" && v.w != nil {
		if text, ok := queryDraft(id, fields); ok {
			for _, c := range v.rows {
				if c.r.id == "text" && c.r.kind == "entry" && text != "" {
					winText(c.hwnd, text)
					user.NewProc("SetFocus").Call(c.hwnd)
					send.Call(c.hwnd, 0xb1, ^uintptr(0), ^uintptr(0))
					break
				}
			}
			return
		}
		v.w.send(id, fields)
	}
}
func (v *winUI) activate(id string, fields map[string]string) bool {
	var button uintptr
	for _, set := range [][]widget{v.rows, v.tabs} {
		for _, c := range set {
			if c.r.id == id {
				button = c.hwnd
			}
			if s, ok := fields[c.r.id]; ok && (c.r.kind == "entry" || c.r.kind == "password") {
				winText(c.hwnd, s)
			}
		}
	}
	if button == 0 {
		return false
	}
	send.Call(button, 0xf5, 0, 0)
	return true
}
func (v *winUI) quit() {
	if v.w != nil {
		v.w.finish()
	}
}
func (v *winUI) proc(hwnd uintptr, message uint32, w, l uintptr) uintptr {
	switch message {
	case desktopAlert:
		switch l {
		case 0x405, 0x202: // NIN_BALLOONUSERCLICK and WM_LBUTTONUP
			user.NewProc("ShowWindow").Call(v.window, 9)
			user.NewProc("SetForegroundWindow").Call(v.window)
			if v.w != nil {
				v.w.followAlert()
			}
			v.dropNotice()
		case 0x403, 0x404:
			v.dropNotice()
		}
		return 0
	case 0x138: // WM_CTLCOLORSTATIC
		for _, row := range v.rows {
			if row.badge != 0 && l == row.badge {
				rgb := uintptr(0x136ac1)
				if row.r.id == "valid" {
					rgb = 0x548415
				}
				gdi.NewProc("SetTextColor").Call(w, rgb)
				gdi.NewProc("SetBkMode").Call(w, 1)
				brush, _, _ := user.NewProc("GetSysColorBrush").Call(5)
				return brush
			}
		}
	case 0x1c: // WM_ACTIVATEAPP
		if hwnd == v.window && v.w != nil {
			v.w.focus(w != 0)
		}
		return 0
	case 0x232: // WM_EXITSIZEMOVE. Keep both panes reachable on very narrow windows.
		if hwnd == v.window {
			var box rect
			user.NewProc("GetWindowRect").Call(hwnd, uintptr(unsafe.Pointer(&box)))
			width, height := int(box.right-box.left), int(box.bottom-box.top)
			if width < v.dp(540) || height < v.dp(510) {
				move(hwnd, int(box.left), int(box.top), max(width, v.dp(540)), max(height, v.dp(510)))
			}
		}
		return 0
	case 5:
		if hwnd == v.window {
			v.layout()
		}
		return 0
	case 0x111:
		if l != 0 {
			code := w >> 16
			if code == 0 {
				v.command(l)
			}
			if code == 6 || code == 0x0100 {
				var box rect
				getRect.Call(v.body, uintptr(unsafe.Pointer(&box)))
				for _, c := range v.rows {
					if c.hwnd == l && (c.y < v.pos || c.y+c.h > v.pos+int(box.bottom)) {
						v.pos = c.y - v.dp(22)
						v.layout()
						break
					}
				}
			}
		}
		return 0
	case 0x20A:
		v.pos -= int(int16(w>>16)) * v.dp(65) / 120
		v.layout()
		return 0
	case 0x115:
		switch w & 65535 {
		case 0:
			v.pos -= v.dp(32)
		case 1:
			v.pos += v.dp(32)
		case 2:
			v.pos -= v.dp(285)
		case 3:
			v.pos += v.dp(285)
		case 4, 5:
			info := scrollInfo{mask: 16}
			info.size = uint32(unsafe.Sizeof(info))
			getScroll.Call(v.body, 1, uintptr(unsafe.Pointer(&info)))
			v.pos = int(info.track)
		case 6:
			v.pos = 0
		case 7:
			v.pos = v.limit
		}
		v.layout()
		return 0
	case 0x113: // WM_TIMER
		for i := range v.rows {
			c := &v.rows[i]
			if !c.r.started.IsZero() {
				label := c.r.clockLabel()
				if label != c.r.text {
					c.r.text = label
					winText(c.hwnd, label)
				}
			}
		}
		if v.w != nil && !v.w.tick() {
			v.dropNotice()
			user.NewProc("KillTimer").Call(hwnd, 1)
			destroy.Call(v.window)
		}
		return 0
	case 0x10:
		if hwnd == v.window {
			v.quit()
		}
		return 0
	case 2:
		if hwnd == v.window {
			user.NewProc("PostQuitMessage").Call(0)
		}
		return 0
	}
	ret, _, _ := defWindow.Call(hwnd, uintptr(message), w, l)
	return ret
}

// Windows takes ownership of the movable handle only after a successful write.
func (v *winUI) copyText(value string) bool {
	text, err := windows.UTF16FromString(value)
	if err != nil {
		return false
	}
	size := uintptr(len(text) * 2)
	h, _, _ := kernel.NewProc("GlobalAlloc").Call(2, size)
	if h == 0 {
		return false
	}
	defer func() {
		if h != 0 {
			kernel.NewProc("GlobalFree").Call(h)
		}
	}()
	ptr, _, _ := kernel.NewProc("GlobalLock").Call(h)
	if ptr == 0 {
		return false
	}
	kernel.NewProc("RtlMoveMemory").Call(ptr, uintptr(unsafe.Pointer(&text[0])), size)
	kernel.NewProc("GlobalUnlock").Call(h)
	if ok, _, _ := user.NewProc("OpenClipboard").Call(v.window); ok == 0 {
		return false
	}
	defer user.NewProc("CloseClipboard").Call()
	if ok, _, _ := user.NewProc("EmptyClipboard").Call(); ok == 0 {
		return false
	}
	if ok, _, _ := user.NewProc("SetClipboardData").Call(13, h); ok == 0 {
		return false
	}
	h = 0
	return true
}

func (v *winUI) wakeUI() { user.NewProc("PostMessageW").Call(v.window, 0x113, 1, 0) }

func runWindow(a *app) error {
	windows.NewLazySystemDLL("comctl32.dll").NewProc("InitCommonControls").Call()
	user.NewProc("SetProcessDPIAware").Call()
	v := &winUI{dpi: 96}
	dc, _, _ := getDC.Call(0)
	dpi, _, _ := gdi.NewProc("GetDeviceCaps").Call(dc, 88)
	releaseDC.Call(0, dc)
	if dpi >= 96 {
		v.dpi = int(dpi)
	}
	v.owner, _, _ = kernel.NewProc("GetModuleHandleW").Call(0)
	cursor, _, _ := user.NewProc("LoadCursorW").Call(0, 32512)
	name := "FastCatNativeWindow"
	wc := class{wndproc: windows.NewCallback(v.proc), instance: v.owner, cursor: cursor, background: 6, name: wide(name)}
	if h, _, e := user.NewProc("RegisterClassW").Call(uintptr(unsafe.Pointer(&wc))); h == 0 {
		return e
	}
	v.window = create(0, name, "FastCat", 0x02cf0000, 0, 0, v.owner)
	if v.window == 0 {
		return errors.New("Window creation failed")
	}
	v.font = winfont(v.dp(16), 400)
	v.large = winfont(v.dp(27), 600)
	v.bold = winfont(v.dp(18), 600)
	for _, f := range []uintptr{v.font, v.large, v.bold} {
		defer deleteObject.Call(f)
	}
	v.status = create(0, "STATIC", "", 0x50000080, v.window, 5, v.owner)
	send.Call(v.status, 0x30, v.font, 0)
	v.body = create(0x10000, name, "", 0x52200000, v.window, 6, v.owner)
	if v.body == 0 {
		return errors.New("Content area creation failed")
	}
	width, _, _ := user.NewProc("GetSystemMetrics").Call(0)
	height, _, _ := user.NewProc("GetSystemMetrics").Call(1)
	ww, hh := min(v.dp(850), int(width)-v.dp(30)), min(v.dp(760), int(height)-v.dp(72))
	move(v.window, (int(width)-ww)/2, (int(height)-hh)/2, ww, hh)
	v.w = newWindow(a, v)
	user.NewProc("ShowWindow").Call(v.window, 5)
	user.NewProc("UpdateWindow").Call(v.window)
	user.NewProc("SetTimer").Call(v.window, 1, 250, 0)
	var m msg
	handle := user.NewProc("GetMessageW")
	dialog := user.NewProc("IsDialogMessageW")
	translate := user.NewProc("TranslateMessage")
	dispatch := user.NewProc("DispatchMessageW")
	for {
		n, _, e := handle.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(n) < 0 {
			v.quit()
			return e
		}
		if n == 0 {
			break
		}
		if ok, _, _ := dialog.Call(v.window, uintptr(unsafe.Pointer(&m))); ok != 0 {
			continue
		}
		translate.Call(uintptr(unsafe.Pointer(&m)))
		dispatch.Call(uintptr(unsafe.Pointer(&m)))
	}
	return v.w.failure
}
func openLink(raw string) error { return windows.ShellExecute(0, wide("open"), wide(raw), nil, nil, 1) }
