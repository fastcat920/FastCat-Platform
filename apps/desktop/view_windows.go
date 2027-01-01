package main

// Win32 owns event dispatch, text input, accessibility, keyboard traversal,
// focus and painting. Network calls only run on the application worker.
import (
	"bytes"
	"errors"
	"image"
	"image/color"
	_ "image/jpeg"
	_ "image/png"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"fastcat.local/platform/design/brand"
	"golang.org/x/sys/windows"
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
	layout            winRecordLayout
	cardX, cardWidth  int
	badge, disclosure uintptr
	hwnd              uintptr
	r                 item
	y, h              int
	planWidth         int
	caption           string
	font, bitmap      uintptr
}
type winUI struct {
	winRecordStyle
	authForm                    bool
	colors                      winPalette
	currentTab                  string
	home                        *winHome
	glyph, detailFont, homeFont uintptr
	feedbackLabel               uintptr
	feedbackVisible             bool
	winLauncher
	cardFrames                  []rect
	textScale                   int
	badges                      badgeCounts
	small                       uintptr
	theme                       string
	brush                       uintptr
	bg, fg                      uintptr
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
func fitBannerText(dc uintptr, text string, width int) string {
	fits := func(s string) bool {
		var calc rect
		drawText.Call(dc, uintptr(unsafe.Pointer(wide(s))), ^uintptr(0), uintptr(unsafe.Pointer(&calc)), 0x400|0x20|0x800)
		return int(calc.right) <= width
	}
	if fits(text) {
		return text
	}
	runes := []rune(text)
	lo, hi := 0, len(runes)
	for lo+1 < hi {
		mid := (lo + hi) / 2
		if fits(string(runes[:mid]) + "…") {
			lo = mid
		} else {
			hi = mid
		}
	}
	return string(runes[:lo]) + "…"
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
func (v *winUI) picture(data []byte, detail string) (handle uintptr, width, height int) {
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
	if detail == "home-brand" {
		scale = float64(v.dp(36)) / float64(cfg.Width)
	} else if detail == "speaker" {
		scale = float64(v.dp(30)) / float64(cfg.Width)
	} else if detail == "avatar" {
		scale = float64(v.dp(52)) / float64(max(cfg.Width, cfg.Height))
	} else if detail == "brand" {
		scale = float64(v.dp(76)) / float64(cfg.Width)
	}
	width = max(1, int(scale*float64(cfg.Width)))
	height = max(1, int(scale*float64(cfg.Height)))
	pixels := make([]byte, width*height*4)
	backdrop := uintptr(0xffffff)
	if detail == "home-brand" {
		backdrop = v.home.background
	}
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			c := color.RGBAModel.Convert(im.At(x*cfg.Width/width, y*cfg.Height/height)).(color.RGBA)
			off := (y*width + x) * 4
			pixels[off], pixels[off+1], pixels[off+2], pixels[off+3] = c.B+byte((backdrop>>16&255)*uintptr(255-c.A)/255), c.G+byte((backdrop>>8&255)*uintptr(255-c.A)/255), c.R+byte((backdrop&255)*uintptr(255-c.A)/255), 255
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
	original := r
	if r.menuRow {
		if r.hasCaption() {
			r.text += "    " + r.menuIndicator()
			if r.value != "" {
				r.text += "\r\n" + r.menuCaption()
			}
		} else {
			if r.value != "" {
				r.text += "    " + r.value
			}
			r.text += "    " + r.menuIndicator()
		}
	}
	ctrl := widget{r: r, font: v.font}
	switch r.kind {
	case "record", "summary":
		style |= 0x0D // SS_OWNERDRAW, keep the full accessible name
	case "metric":
		style |= 1 // SS_CENTER
		r.text += "\r\n" + r.value
		ctrl.r.text = r.text
	case "planText":
		if richEdit.Load() == nil {
			kind = "RICHEDIT50W"
			style |= 0x4 | 0x800 // multiline, read-only
			r.text = strings.ReplaceAll(r.text, "\n", "\r")
		}
	case "title":
		ctrl.font = v.large
		if r.detail == "home-brand" {
			ctrl.bitmap, _, _ = v.picture(brand.Logo, "home-brand")
			style |= 0x0D
		}
	case "heading":
		ctrl.font = v.bold
		if r.detail == "connection-status" || r.detail == "connection-online" {
			style |= 1 // SS_CENTER
		}
	case "nav", "button", "primary":
		kind = "BUTTON"
		style |= 0x10000 | 0x4000 | 0x2000
		if r.detail == "banner-title" {
			style &^= 0x2000
			style |= 0x0100 // BS_LEFT
		}
		if r.kind == "primary" {
			style |= 1
			ctrl.font = v.bold
		}
		if strings.HasPrefix(r.id, "routing-mode:") {
			style = 0x50011004 // BS_PUSHLIKE | BS_RADIOBUTTON | WS_TABSTOP
		}
		if r.period != nil {
			if v.colors.contrast {
				style |= 0x0100 | 4 // BS_LEFT | BS_RADIOBUTTON
			} else {
				style = 0x5001000B // BS_OWNERDRAW, same native keyboard handling as menu rows
				if r.period.selected {
					r.text = tr("已选择") + "  " + r.text
				}
			}
		}
		if r.listButton() {
			if r.routeRow() {
				r.text = r.routeLabel()
			}
			ctrl.r = original
			if r.routeSelected || r.hasCaption() {
				ctrl.font = v.homeFont
			}
		}
		if r.record != nil || r.powerButton() || r.badged() || r.capsule() || r.listButton() || v.homeControl(r) {
			style = 0x5001000B // WS_CHILD | WS_VISIBLE | WS_TABSTOP | BS_OWNERDRAW
		}
		if r.kind == "nav" || r.footerButton() || r.detail == "home-tool" {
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
	case "checkbox":
		kind = "BUTTON"
		style |= 0x10000 | 3 | 0x2000
	case "receipt":
		kind = "EDIT"
		// Selectable, read-only receipt. Never include it in submitted fields.
		style |= 0x10000 | 0x80 | 0x800
	case "entry", "password":
		kind = "EDIT"
		ex = 0x200
		if r.id == "addresses" || r.kind == "entry" && r.id == "text" && r.text == tr("消息") {
			style |= 0x10000 | 0x4 | 0x40 | 0x1000 | 0x200000
		} else {
			style |= 0x10000 | 0x80
		}
		if r.kind == "password" {
			style |= 0x20
		}
		r.text = r.detail
		if r.id == "addresses" {
			r.text = strings.ReplaceAll(r.detail, "\n", "\r\n")
		}
	case "image":
		style |= 0x0e | 0x200
		ctrl.bitmap, _, ctrl.h = v.picture(r.image, r.detail)
	}
	if r.detail == "home-brand" {
		parent = v.window
	}
	if r.inCard() {
		if r.kind == "note" || r.kind == "label" {
			ctrl.font = v.detailFont
		}
		if r.detail == "plan-cost" {
			ctrl.font = v.bold
		}
		if r.kind == "heading" {
			ctrl.font = v.homeFont
		}
	}
	if kind == "STATIC" && r.kind != "image" {
		style |= 0x80
		if r.kind == "label" || r.kind == "note" {
			if r.chatBubble() {
				style |= 0x000D // SS_OWNERDRAW keeps the accessible static text
			} else if r.detail == "outgoing" {
				style |= 2
			} else if r.detail == "notice" {
				style |= 1
			}
		}
	}
	if r.badged() {
		r.text = v.badgeLabel(r)
	}
	ctrl.hwnd = create(ex, kind, r.text, style, parent, uintptr(id), v.owner)
	if r.disabled {
		enable.Call(ctrl.hwnd, 0)
	}
	if r.hasDelay() {
		// Keep tab order in reading order: choice, measurement, disclosure.
		secondary := func(name string) uintptr {
			b := create(0, "BUTTON", name, 0x5001400b, parent, 0, v.owner) // WS_TABSTOP | BS_NOTIFY | BS_OWNERDRAW
			send.Call(b, 0x30, ctrl.font, 1)
			return b
		}
		ctrl.badge = secondary(r.detail)
		if r.foldAction() != "" {
			ctrl.disclosure = secondary(r.foldLabel())
		}
	}
	if kind == "RICHEDIT50W" && ctrl.hwnd == 0 {
		ctrl.hwnd = create(0, "STATIC", ctrl.r.text, 0x50000080, parent, uintptr(id), v.owner)
		kind = "STATIC"
	}
	send.Call(ctrl.hwnd, 0x30, ctrl.font, 1)
	if r.kind == "checkbox" && r.detail == "on" {
		send.Call(ctrl.hwnd, 0xf1, 1, 0)
	}

	if r.period != nil && v.colors.contrast && r.period.selected {
		send.Call(ctrl.hwnd, 0xf1, 1, 0)
	}
	if kind == "RICHEDIT50W" {
		v.formatPlan(&ctrl)
	}
	if r.kind == "progress" {
		pct, _ := strconv.Atoi(r.detail)
		send.Call(ctrl.hwnd, 0x402, uintptr(pct), 0)
	}
	if ctrl.bitmap != 0 && r.kind == "image" {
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
			if c.disclosure != 0 {
				destroy.Call(c.disclosure)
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
func (v *winUI) badgeLabel(r item) string {
	if r.kind == "nav" && r.id == v.currentTab {
		r.text = tr("已选择") + "  " + r.text
	}
	if n := v.badges.count(r.id); n > 0 {
		return r.text + " " + strings.Replace(tr("{0} 条未读"), "{0}", strconv.Itoa(n), 1)
	}
	return r.text
}
func (v *winUI) display(p page) {
	if p.keep && p.slide != nil {
		v.updateBulletin(p.slide)
		return
	}
	winText(v.window, tr("快猫"))
	if p.delays == nil && v.badges != p.badges {
		if v.badges.count("home") != p.badges.count("home") {
			v.showBadge(p.badges.count("home"))
		}
		v.badges = p.badges
		if p.keep {
			for _, group := range [][]widget{v.tabs, v.rows} {
				for _, c := range group {
					if c.r.badged() {
						winText(c.hwnd, v.badgeLabel(c.r))
						user.NewProc("InvalidateRect").Call(c.hwnd, 0, 0)
					}
				}
			}
		}
	}
	if p.delays != nil {
		for i := range v.rows {
			c := &v.rows[i]
			if c.r.hasDelay() && c.badge != 0 {
				enable.Call(c.badge, map[bool]uintptr{true: 0, false: 1}[p.measuring])
			}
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
				if (p.section == "support" || p.section == "toolLog") && previous == c.hwnd {
					active = c.r.id
					send.Call(c.hwnd, 0xb0, uintptr(unsafe.Pointer(&start)), uintptr(unsafe.Pointer(&end))) // EM_GETSEL
				}
			}
		}
	}
	send.Call(v.window, 11, 0, 0)
	v.clear()
	v.home = nil
	if p.theme != v.theme || p.records != v.records {
		v.records = p.records
		v.theme = p.theme
		if v.brush != 0 {
			gdi.NewProc("DeleteObject").Call(v.brush)
			v.brush = 0
		}
		if v.theme != "" || v.records {
			v.bg, v.fg = 0xfbf6f4, 0x3a2216
			if v.theme == "dark" {
				v.bg, v.fg = 0x1d1410, 0xfff2ed
			}
			if v.records {
				v.bg = colorRef(recordRGB("page", v.theme == "dark"))
				v.fg = colorRef(recordRGB("", v.theme == "dark"))
			}
			v.brush, _, _ = gdi.NewProc("CreateSolidBrush").Call(v.bg)
		}
	}
	v.colors = v.panelPalette()
	v.currentTab = p.tab()
	v.authForm = p.section == "login" || p.section == "register"
	if !p.preserveScroll && p.focus == "" && active == "" {
		v.pos = 0
	}
	for i, r := range p.tabs {
		v.tabs = append(v.tabs, v.make(r, 100+i))
	}
	add := func(r item) { v.rows = append(v.rows, v.make(r, 1000+len(v.rows))) }
	if p.homePage() {
		v.makeHome(p, add)
	} else {
		add(item{kind: "title", text: p.title})
	}
	if !p.homePage() && p.shortcut.id != "" {
		if p.support.id != "" {
			p.shortcut.detail = "pair-left"
			p.support.detail = "pair-right"
			add(p.shortcut)
			add(p.support)
		} else {
			add(p.shortcut)
		}
	} else if !p.homePage() && p.support.id != "" {
		add(p.support)
	}
	var focus uintptr
	for _, r := range p.displayRows() {
		if r.homeCard && p.slide != nil {
			continue
		}
		if !p.records && (r.kind == "entry" || r.kind == "password") && !(p.section == "support" && r.id == "text") {
			add(item{kind: "note", text: r.text, serviceCard: r.serviceCard})
		}
		add(r)
		if p.focus != "" && r.id == p.focus || active != "" && r.id == active {
			focus = v.rows[len(v.rows)-1].hwnd
		} else if p.focus != "" && r.foldAction() == p.focus {
			focus = v.rows[len(v.rows)-1].disclosure
		}
		if r.hasDelay() && p.measuring {
			enable.Call(v.rows[len(v.rows)-1].badge, 0)
		}
		if r.id == "latency" && p.measuring {
			enable.Call(v.rows[len(v.rows)-1].hwnd, 0)
		}
		if r.id == "email" && p.loginEmail != "" {
			winText(v.rows[len(v.rows)-1].hwnd, p.loginEmail)
		}
		if r.id == "password" && p.loginPassword != "" {
			winText(v.rows[len(v.rows)-1].hwnd, p.loginPassword)
		}
		if value, ok := draft[r.id]; ok {
			winText(v.rows[len(v.rows)-1].hwnd, value)
		}
		if focus == 0 && (r.kind == "entry" || r.kind == "password") {
			focus = v.rows[len(v.rows)-1].hwnd
		}
	}
	if p.chat.Thread != "" {
		v.pos = 1 << 28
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

// A passive, non-activating status over the right pane. Never move
// the form, steal keyboard focus, or cover the fixed payment action.
func (v *winUI) showFeedback(text string) {
	if v.feedbackLabel == 0 {
		return
	}
	v.feedbackVisible = text != ""
	if text == "" {
		user.NewProc("ShowWindow").Call(v.feedbackLabel, 0)
		return
	}
	winText(v.feedbackLabel, text)
	var r rect
	getRect.Call(v.window, uintptr(unsafe.Pointer(&r)))
	v.placeFeedback(v.sidebarWidth(int(r.right)), int(r.right), int(r.bottom))
}

func (v *winUI) sidebarWidth(width int) int {
	if len(v.tabs) == 0 {
		return 0
	}
	return min(width/3, max(v.dp(161), v.sp(144)))
}

func (v *winUI) placeFeedback(side, width, height int) {
	if !v.feedbackVisible || width <= side || height <= 0 {
		return
	}
	w, h := min(v.sp(255), width-side), max(v.dp(40), v.sp(34))
	bottom := v.dp(22)
	for _, c := range v.rows {
		if c.r.footerButton() {
			bottom += c.h + v.dp(fcActionGap)
			break
		}
	}
	x, y := side+(width-side-w)/2, max(height-h-bottom, 0)
	// Win32 owns the region only after a successful SetWindowRgn.
	if region, _, _ := gdi.NewProc("CreateRoundRectRgn").Call(0, 0, uintptr(w+1), uintptr(h+1), uintptr(h), uintptr(h)); region != 0 {
		if ok, _, _ := user.NewProc("SetWindowRgn").Call(v.feedbackLabel, region, 1); ok == 0 {
			deleteObject.Call(region)
		}
	}
	user.NewProc("SetWindowPos").Call(v.feedbackLabel, 0, uintptr(x), uintptr(y), uintptr(w), uintptr(h), 0x50) // SWP_NOACTIVATE | SWP_SHOWWINDOW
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
	side := v.sidebarWidth(ww)
	if side > 0 {
		for i, c := range v.tabs {
			move(c.hwnd, v.dp(12), v.dp(26+i*(fcHeightAction+9)), side-v.dp(24), v.dp(fcHeightAction))
		}
	}
	v.placeFeedback(side, ww, hh)
	move(v.status, side+v.dp(18), v.dp(9), ww-side-v.dp(32), v.dp(27))
	bar := v.dp(39)
	if v.home != nil {
		bar = v.layoutHomeHeader(ww, side)
	}
	view := max(hh-bar, 1)
	width := max(ww-side-v.dp(74), 1)
	if v.records {
		width = min(v.dp(760), max(ww-side-v.dp(52), 1))
	}
	// Keep the connection controls and route options visible together on wide windows.
	split := -1
	gap := v.dp(32)
	if v.home == nil && width >= v.dp(800) {
		for i, row := range v.rows {
			if (row.r.id == "routing-mode:rule" || (row.r.kind == "heading" && row.r.text == tr("帮助与设置"))) && i > 0 {
				split = i
				break
			}
		}
	}
	planCount := 0
	for _, row := range v.rows {
		planCount = max(planCount, row.r.planCard)
	}
	gridGap := v.dp(fcActionGap)
	grid := fitPlans(width, planCount, v.dp(fcPlanMin), v.dp(fcPlanMax), gridGap)
	if split >= 0 {
		width = min(width, v.dp(1080))
	} else if v.home != nil {
		width = min(width, v.dp(homeWidth))
	} else if v.authForm {
		width = min(width, v.dp(authFormWidth))
	} else if planCount == 0 && !v.records {
		width = min(width, v.dp(640))
	}
	hadFrames := len(v.cardFrames) != 0
	v.cardFrames = v.cardFrames[:0]
	x := (ww - side - width - v.dp(20)) / 2
	if split >= 0 {
		width = (width - gap) / 2
	}
	// Match the native toolbar when there is space. On narrow windows keep
	// the two actions on their own row, with room for both counters.
	headerPair := v.home == nil && len(v.rows) > 2 && v.rows[1].r.toolbar && v.rows[2].r.toolbar && width >= v.dp(472)
	actionWidth, actionGap := v.dp(152), v.dp(8)
	dc, _, _ := getDC.Call(v.body)
	firstHeight := 0
	y := v.dp(8)
	rowTop, rowBottom, rowFirst := 0, 0, 0
	for i := range v.rows {
		c := &v.rows[i]
		width, x := width, x
		if v.home != nil {
			if i < v.home.header {
				continue
			}
			if c.r.homeCard {
				if i == v.home.header {
					v.cardFrames = append(v.cardFrames, rect{left: int32(x), top: int32(y), right: int32(x + width)})
					y += v.dp(10)
				}
				inset := min(v.dp(16), width/8)
				x, width = x+inset, width-inset*2
				c.cardX, c.cardWidth = x, width
			}
		}
		if index := c.r.serviceCard; index > 0 {
			inset := min(v.dp(14), width/8)
			if v.records {
				inset = min(v.dp(c.r.cardPad), width/8)
			}
			if i == 0 || v.rows[i-1].r.serviceCard != index {
				v.cardFrames = append(v.cardFrames, rect{left: int32(x), right: int32(x + width), top: int32(y)})
				y += inset
			}
			x, width = x+inset, width-2*inset
			c.cardX, c.cardWidth = x, width
		}
		if index := c.r.planCard; index > 0 {
			col := (index - 1) % grid.columns
			inset := min(v.dp(14), grid.card/5)
			x += grid.offset + col*(grid.card+gridGap)
			width = max(1, grid.card-2*inset)
			if i == 0 || v.rows[i-1].r.planCard != index {
				if col == 0 {
					rowTop, rowBottom, rowFirst = y, y, i
				}
				y = rowTop + inset
				v.cardFrames = append(v.cardFrames, rect{left: int32(x), right: int32(x + grid.card), top: int32(rowTop)})
			}
			x += inset
			c.cardX, c.cardWidth = x, width
		}
		if i == split {
			firstHeight, y = y, v.dp(8)
		}
		c.y = y
		switch {
		case c.r.detail == "home-title", c.r.detail == "home-date":
			c.h = v.dp(32)
		case c.r.detail == "home-body":
			c.h = max(v.dp(52), v.sp(52))
		case c.r.detail == "home-dot":
			c.h = v.dp(24)
		case c.r.detail == "banner-title", c.r.detail == "banner-close":
			c.h = v.dp(40)
			if c.r.detail == "banner-title" {
				prev, _, _ := selectObject.Call(dc, c.font)
				winText(c.hwnd, fitBannerText(dc, c.r.text, width-v.dp(144)))
				selectObject.Call(dc, prev)
			}
		case c.r.record != nil:
			c.h = v.recordLayout(dc, c, c.r.recordWidth(width, v.dp))
		case c.r.summary != nil:
			c.h = v.layoutService(dc, width, c.r.summary, false, c.r.inCard())
		case c.r.period != nil && !v.colors.contrast:
			c.h = max(v.dp(c.r.minHeight()), v.sp(54)+v.dp(12))
		case c.r.listButton() && !v.homeControl(c.r):
			limit := width
			if c.r.hasDelay() {
				limit -= v.dp(routeDisclosureColumn) + v.routeDelayWidth() + v.dp(8)
			}
			c.h = v.layoutListRow(dc, max(1, limit), *c, nil)
		case c.r.kind == "progress":
			c.h = v.dp(9)
		case c.r.kind == "entry", c.r.kind == "password", c.r.kind == "receipt":
			c.h = v.dp(33)
			if c.r.id == "addresses" {
				c.h = max(v.dp(154), v.sp(128))
			} else if v.records {
				c.h = v.dp(44)
			}
			if c.r.kind == "entry" && c.r.id == "text" && c.r.text == tr("消息") {
				c.h = v.dp(78)
			}
		case c.r.kind == "image":
			c.h = max(c.h, v.dp(2))
		default:
			limit := width
			if headerPair && i < 3 {
				limit = actionWidth
				if i == 0 {
					limit = width - 2*(actionWidth+actionGap)
				}
			} else if c.r.detail == "pair-left" || c.r.detail == "pair-right" {
				limit = (width - v.dp(fcActionGap)) / 2
			} else if c.r.detail == "tab-first" || c.r.detail == "tab-middle" || c.r.detail == "tab-last" {
				limit = max(1, (width-v.dp(16))/3)
			}
			if c.badge != 0 {
				limit = max(1, limit-v.dp(122))
			}
			button := c.r.kind == "button" || c.r.kind == "primary"
			if button {
				limit = max(1, limit-v.dp(25))
				if c.r.detail == "unread" {
					limit = max(1, limit-v.dp(16))
				}
			}
			if c.r.chatBubble() {
				limit = chatTextWidth(width, v.dp)
			}
			calc := rect{right: int32(limit)}
			prev, _, _ := selectObject.Call(dc, c.font)
			drawText.Call(dc, uintptr(unsafe.Pointer(wide(c.r.noticeLabel()))), ^uintptr(0), uintptr(unsafe.Pointer(&calc)), 0x400|0x10|0x800)
			selectObject.Call(dc, prev)
			c.h = max(v.dp(23), int(calc.bottom)+v.dp(5))
			if c.r.chatBubble() {
				c.h += v.dp(13)
			}
			if c.r.kind == "planText" {
				// First measure natural formatted line widths without wrapping, then
				// request the height at the constrained display width.
				c.planWidth = 0
				send.Call(c.hwnd, 0x448, 0, 1) // EM_SETTARGETDEVICE, no wrapping
				send.Call(c.hwnd, 0x441, 0, 0) // EM_REQUESTRESIZE
				w := c.planWidth
				if c.r.detail == "article" || w <= 0 || w > width {
					w = width
				}
				send.Call(c.hwnd, 0x448, 0, 0)
				move(c.hwnd, x+(width-w)/2, c.y-v.pos, w, c.h)
				send.Call(c.hwnd, 0x441, 0, 0)
				c.planWidth = w
				inset := v.dp(8)
				if c.r.detail != "article" {
					inset = max(inset, (v.dp(fcHeightDescription)-c.h)/2)
				}
				c.y += inset
				y += inset * 2
			}
			if button || c.r.kind == "metric" {
				c.h = max(v.dp(c.r.minHeight()), int(calc.bottom)+v.dp(12))
			}
		}
		if c.r.footerButton() {
			view = max(1, view-c.h-2*v.dp(fcActionGap))
			continue
		}
		if c.r.powerButton() {
			c.h = min(width, v.dp(homePowerSize))
		}
		if c.r.homeCard {
			if c.r.detail == "home-date" || c.r.detail == "home-dot" && i > 0 && v.rows[i-1].r.detail == "home-dot" {
				c.y = v.rows[i-1].y
			}
			y = c.y + c.h + v.dp(4)
		} else if headerPair && (i == 1 || i == 2) {
			c.y = v.rows[0].y
			c.h = max(c.h, v.rows[i-1].h)
			if i == 2 {
				v.rows[1].h = c.h
			}
			y = max(y, c.y+c.h+v.dp(fcActionGap))
		} else if c.r.id == "text" && i > 0 && v.rows[i-1].r.id == "chat-photo" {
			c.y = v.rows[i-1].y
			y = c.y + c.h + v.dp(fcActionGap)
		} else if c.r.id == "chat-emoji" && i > 0 {
			c.y = v.rows[i-1].y
		} else if (c.r.detail == "pair-right" || c.r.detail == "banner-close" || c.r.iconAction || c.r.detail == "segment-right" || c.r.detail == "tab-middle" || c.r.detail == "tab-last") && i > 0 {
			first := &v.rows[i-1]
			c.y = first.y
			c.h = max(c.h, first.h)
			first.h = c.h
			if c.r.detail == "tab-last" && i >= 2 {
				v.rows[i-2].h = c.h
			}
			y = c.y + c.h + v.dp(fcActionGap)
		} else if i == 1 && width >= v.dp(350) && c.r.toolbar && c.r.detail != "pair-left" {
			c.y = v.rows[0].y
			y = max(y, c.y+c.h+v.dp(fcActionGap))
		} else {
			y += c.h + v.dp(fcActionGap)
		}
		if v.records && c.r.serviceCard > 0 {
			y = c.y + c.h + v.dp(c.r.cardGap)
		}
		if index := c.r.planCard; index > 0 && (i+1 == len(v.rows) || v.rows[i+1].r.planCard != index) {
			rowBottom = max(rowBottom, y+v.dp(2))
			if index%grid.columns == 0 || index == planCount {
				for j := rowFirst; j <= i; j++ {
					row := &v.rows[j]
					v.cardFrames[row.r.planCard-1].bottom = int32(rowBottom)
					if row.r.kind == "primary" {
						row.y = rowBottom - v.dp(2) - gridGap - row.h
					}
				}
				y = rowBottom + gridGap
			}
		}
		if id := c.r.serviceCard; id > 0 && (i+1 == len(v.rows) || v.rows[i+1].r.serviceCard != id) {
			if v.records {
				y = c.y + c.h + v.dp(c.r.cardPad)
			} else {
				y += v.dp(3)
			}
			v.cardFrames[len(v.cardFrames)-1].bottom = int32(y)
			y += v.dp(fcActionGap)
		}
		if c.r.homeCard && (i+1 == len(v.rows) || !v.rows[i+1].r.homeCard) {
			first := i
			for first > 0 && v.rows[first-1].r.homeCard {
				first--
			}
			frame := &v.cardFrames[len(v.cardFrames)-1]
			bottom := max(int(frame.top)+v.dp(homeInfoHeight), y+v.dp(6))
			extra := bottom - y - v.dp(6)
			for j := first; j <= i; j++ {
				if v.home.slide == nil {
					v.rows[j].y += extra / 2
				} else if v.rows[j].r.detail == "home-dot" {
					v.rows[j].y += extra
				}
			}
			frame.bottom = int32(bottom)
			y = bottom + v.dp(fcActionGap)
		}
	}
	releaseDC.Call(v.body, dc)
	if v.home != nil && y < view {
		v.spaceHome(view - y)
		y = view
	}
	move(v.body, side, bar, ww-side, view)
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
		x, width := x, width
		if c.r.planCard > 0 || c.r.serviceCard > 0 || c.r.homeCard {
			x, width = c.cardX, c.cardWidth
		}
		if v.home != nil && (i < v.home.header || v.placeBulletin(c, x, width)) {
			continue
		}
		if headerPair && i < 3 {
			left, available := x, width-2*(actionWidth+actionGap)
			if i > 0 {
				left, available = x+width-actionWidth-(2-i)*(actionWidth+actionGap), actionWidth
			}
			move(c.hwnd, left, c.y-v.pos, available, c.h)
		} else if c.r.footerButton() {
			move(c.hwnd, side+x, hh-c.h-v.dp(fcActionGap), width, c.h)
		} else if c.r.kind == "planText" && c.planWidth > 0 {
			move(c.hwnd, x+(width-c.planWidth)/2, c.y-v.pos, c.planWidth, c.h)
		} else if c.r.powerButton() {
			move(c.hwnd, x+(width-c.h)/2, c.y-v.pos, c.h, c.h)
		} else if c.r.id == "chat-emoji" && i > 1 && v.rows[i-2].r.id == "chat-photo" {
			picture, prev := v.rows[i-2], v.rows[i-1]
			left, right := v.dp(46), min(v.dp(86), width/4)
			gap := v.dp(6)
			top := prev.y - v.pos
			move(picture.hwnd, x, top+(prev.h-left)/2, left, left)
			move(prev.hwnd, x+left+gap, top, max(1, width-left-right-2*gap), prev.h)
			move(c.hwnd, x+width-right, top+(prev.h-left)/2, right, left)
		} else if c.r.record != nil {
			recordWidth := c.r.recordWidth(width, v.dp)
			if c.r.iconAction || c.r.detail == "segment-right" {
				x += width - recordWidth
			}
			move(c.hwnd, x, c.y-v.pos, recordWidth, c.h)
		} else if c.r.detail == "banner-title" {
			move(c.hwnd, x, c.y-v.pos, max(1, width-v.dp(118)), c.h)
		} else if c.r.detail == "banner-close" {
			move(c.hwnd, x+width-v.dp(110), c.y-v.pos, v.dp(110), c.h)
		} else if c.r.detail == "tab-first" || c.r.detail == "tab-middle" || c.r.detail == "tab-last" {
			third := max(1, (width-v.dp(16))/3)
			left := x
			if c.r.detail == "tab-middle" {
				left += (width - third) / 2
			} else if c.r.detail == "tab-last" {
				left += width - third
			}
			move(c.hwnd, left, c.y-v.pos, third, c.h)
		} else if c.r.detail == "pair-left" || c.r.detail == "pair-right" {
			gap := v.dp(fcActionGap)
			if strings.HasPrefix(c.r.id, "routing-mode:") {
				span := min(width, max(v.dp(homeSegmentWidth), v.sp(260)))
				x += (width - span) / 2
				width = span
				gap = 0
			}
			half := max(1, (width-gap)/2)
			left := x
			if c.r.detail == "pair-right" {
				left += width - half
			}
			move(c.hwnd, left, c.y-v.pos, half, c.h)
		} else if i == 1 && width >= v.dp(350) && c.r.toolbar && c.r.detail != "pair-left" {
			move(c.hwnd, x+width-v.dp(170), c.y-v.pos, v.dp(170), c.h)
		} else if i == 0 && width >= v.dp(350) && len(v.rows) > 1 && v.rows[1].r.toolbar && v.rows[1].r.detail != "pair-left" {
			move(c.hwnd, x, c.y-v.pos, width-v.dp(178), c.h)
		} else if c.r.hasDelay() {
			limit := width - v.dp(routeDisclosureColumn)
			size := v.routeDelayWidth()
			move(c.hwnd, x, c.y-v.pos, max(1, limit-size-v.dp(8)), c.h)
			move(c.badge, x+limit-size, c.y-v.pos, size, c.h)
			if c.disclosure != 0 {
				move(c.disclosure, x+limit+v.dp(8), c.y-v.pos, v.dp(routeDisclosureColumn-8), c.h)
			}
		} else if c.badge != 0 {
			move(c.hwnd, x, c.y-v.pos, max(1, width-v.dp(122)), c.h)
			move(c.badge, x+width-v.dp(114), c.y-v.pos, v.dp(114), c.h)
		} else {
			move(c.hwnd, x, c.y-v.pos, width, c.h)
		}
	}
	if hadFrames || len(v.cardFrames) > 0 {
		user.NewProc("InvalidateRect").Call(v.body, 0, 1)
	}
}
func (v *winUI) atChatEnd() bool { return v.limit-v.pos <= v.dp(28) }
func (v *winUI) running(on bool) {
	if v.home != nil {
		if !on && v.home.connecting {
			v.home.connecting = false
			v.animateHome()
		}
		for _, row := range v.rows[:v.home.header] {
			if row.r.toolbar {
				enable.Call(row.hwnd, map[bool]uintptr{true: 0, false: 1}[on])
			}
		}
	}
	if on {
		winText(v.status, tr("正在处理…"))
	} else {
		winText(v.status, "")
	}
	enable.Call(v.body, uintptr(map[bool]int{true: 0, false: 1}[on]))
	for _, c := range v.rows {
		if c.r.footerButton() {
			enable.Call(c.hwnd, uintptr(ynWeight(on || c.r.disabled, 0, 1)))
		}
	}
}
func (v *winUI) command(handle uintptr) {
	for _, c := range v.tabs {
		if c.hwnd == handle && v.w != nil {
			v.w.send("@tab:"+c.r.id, nil)
			return
		}
	}
	fields := map[string]string{}
	id := ""
	for _, c := range v.rows {
		if c.r.kind == "password" || c.r.kind == "entry" {
			fields[c.r.id] = readControl(c.hwnd)
		}
		if c.r.kind == "checkbox" {
			checked, _, _ := send.Call(c.hwnd, 0xf0, 0, 0)
			if checked == 1 {
				fields[c.r.id] = "yes"
			} else if c.hwnd == handle && c.r.id == "remember" {
				v.w.send("forget-login", nil)
				return
			}
		}
		if c.disclosure != 0 && c.disclosure == handle {
			id = c.r.foldAction()
		}
		if c.badge == handle && c.r.hasDelay() {
			id = "latency:" + c.r.id
		}
		if c.hwnd == handle && (c.r.kind == "button" || c.r.kind == "primary") {
			id = c.r.id
		}
	}
	if id != "" && v.w != nil {
		if id == "@more" {
			v.showHomeOptions(handle)
			return
		}
		if id == "chat-photo" {
			v.openPhoto()
			return
		}
		if id == "chat-emoji" {
			for _, c := range v.rows {
				if c.r.kind != "entry" || c.r.id != "text" {
					continue
				}
				menu, _, _ := user.NewProc("CreatePopupMenu").Call()
				if menu == 0 {
					return
				}
				defer user.NewProc("DestroyMenu").Call(menu)
				choices := strings.Fields("😀 😃 😄 😁 😆 😅 😂 🤣 😊 🙂 🙃 😉 😍 🥰 😘 😎 🤔 🧐 😮 😯 😱 😢 😭 😓 😬 🥹 😔 😤 😡 🤯 😴 🫡 👍 👎 👌 🙌 👏 🤝 🙏 💪 👋 🤗 🤞 🫶 ❤️ 💙 💚 💛 🎉 🎊 ✨ 🔥 💡 ✅ ❌ ⚠️ ❓ 💬 📱 💻 🌐 🔗 🐱 🚀")
				for i, choice := range choices {
					var flags uintptr
					if i > 0 && i%8 == 0 {
						flags = 0x40
					}
					user.NewProc("AppendMenuW").Call(menu, flags, uintptr(i+1), uintptr(unsafe.Pointer(wide(choice))))
				}
				var box rect
				user.NewProc("GetWindowRect").Call(handle, uintptr(unsafe.Pointer(&box)))
				selected, _, _ := user.NewProc("TrackPopupMenu").Call(menu, 0x122, uintptr(box.left), uintptr(box.top), 0, v.window, 0)
				user.NewProc("SetFocus").Call(c.hwnd)
				if selected > 0 && selected <= uintptr(len(choices)) {
					send.Call(c.hwnd, 0xc2, 1, uintptr(unsafe.Pointer(wide(choices[selected-1]))))
				}
				break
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
			} else if c.disclosure != 0 && id == c.r.foldAction() {
				button = c.disclosure
			} else if c.r.hasDelay() && id == "latency:"+c.r.id {
				button = c.badge
			}
			if c.r.id == "agree" && fields["agree"] == "yes" {
				send.Call(c.hwnd, 0xf1, 1, 0)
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

// DRAWITEMSTRUCT for a native BUTTON. Windows retains keyboard focus,
// hit testing and the accessible Connect / Disconnect action name.
type powerDraw struct {
	control, id, item, action, state uint32
	window, dc                       uintptr
	bounds                           rect
	data                             uintptr
}

// Keep the full count in the accessible button name; only the visual
// pill is capped. The button itself keeps keyboard focus and hit testing.
func (v *winUI) drawBadged(d *powerDraw, row widget) {
	dc := d.dc
	saved, _, _ := gdi.NewProc("SaveDC").Call(dc)
	defer gdi.NewProc("RestoreDC").Call(dc, saved)
	box := d.bounds
	fg := v.fg
	nav := row.r.kind == "nav"
	if !v.colors.contrast {
		roundFill(dc, box, 0, v.colors.background)
		fg = v.colors.ink
		if nav && row.r.id == v.currentTab {
			roundFill(dc, box, v.dp(24), fcBrandRef)
			fg = 0xffffff
		} else if !nav || d.state&1 != 0 {
			fill := v.colors.card
			if d.state&1 != 0 {
				fill = v.colors.track
			}
			roundFill(dc, box, v.dp(40), fill)
		}
	} else {
		flags := uintptr(0x10)
		if d.state&1 != 0 {
			flags |= 0x200
		}
		user.NewProc("DrawFrameControl").Call(dc, uintptr(unsafe.Pointer(&box)), 4, flags)
		fg, _, _ = user.NewProc("GetSysColor").Call(18)
	}
	if d.state&4 != 0 {
		fg, _, _ = user.NewProc("GetSysColor").Call(17)
	}
	if d.state&0x10 != 0 {
		user.NewProc("DrawFocusRect").Call(dc, uintptr(unsafe.Pointer(&box)))
	}
	gdi.NewProc("SetBkMode").Call(dc, 1)
	dp := func(i int) int32 { return int32(v.dp(i)) }
	box.left += dp(5)
	box.right -= dp(5)
	if d.state&1 != 0 {
		box.top += dp(2)
	}
	if label := badgeText(v.badges.count(row.r.id)); label != "" {
		pill := box
		pill.top = (box.top + box.bottom - dp(20)) / 2
		pill.bottom = pill.top + dp(20)
		pill.left = pill.right - int32(v.sp(20+7*(len(label)-1)))
		box.right = pill.left - dp(3)
		color := uintptr(fcBrandRef)
		if row.r.kind == "nav" {
			color = fcAttentionRef
		}
		brush, _, _ := gdi.NewProc("CreateSolidBrush").Call(color)
		nullPen, _, _ := gdi.NewProc("GetStockObject").Call(8)
		old, _, _ := selectObject.Call(dc, brush)
		selectObject.Call(dc, nullPen)
		gdi.NewProc("RoundRect").Call(dc, uintptr(pill.left), uintptr(pill.top), uintptr(pill.right), uintptr(pill.bottom), uintptr(dp(20)), uintptr(dp(20)))
		selectObject.Call(dc, old)
		deleteObject.Call(brush)
		selectObject.Call(dc, v.small)
		gdi.NewProc("SetTextColor").Call(dc, 0xffffff)
		drawText.Call(dc, uintptr(unsafe.Pointer(wide(label))), ^uintptr(0), uintptr(unsafe.Pointer(&pill)), 0x825)
	}
	if nav {
		if v.colors.contrast && v.currentTab == row.r.id {
			row.r.text = "✓ " + row.r.text
		}
		if sym, ok := menuSymbols[row.r.id]; ok && box.right-box.left > dp(78) {
			icon := box
			icon.left += dp(4)
			icon.right = icon.left + dp(22)
			homeText(dc, v.glyph, fg, sym.windows, icon, 0x25)
			box.left = icon.right + dp(7)
		}
		homeText(dc, v.homeFont, fg, row.r.text, box, 0x24)
		return
	}
	selectObject.Call(dc, row.font)
	gdi.NewProc("SetTextColor").Call(dc, fg)
	drawText.Call(dc, uintptr(unsafe.Pointer(wide(row.r.text))), ^uintptr(0), uintptr(unsafe.Pointer(&box)), 0x8825)
}

func (v *winUI) proc(hwnd uintptr, message uint32, w, l uintptr) uintptr {
	if v.taskbarReady != 0 && message == v.taskbarReady && hwnd == v.window {
		v.connectTaskbar()
		return 0
	}
	switch message {
	case 0x1a: // WM_SETTINGCHANGE
		if hwnd == v.window && v.status != 0 {
			colors := v.panelPalette()
			if v.refreshFonts() || colors != v.colors {
				v.colors = colors
				if v.home != nil {
					v.home.winPalette = colors
				}
				v.layout()
				user.NewProc("RedrawWindow").Call(v.window, 0, 0, 0x85)
			}
		}
	case 0x4e: // WM_NOTIFY
		if hwnd == v.body {
			v.planNotification(w, l)
		}
	case 0x2b: // WM_DRAWITEM
		var row widget
		switch {
		case w >= 100 && w-100 < uintptr(len(v.tabs)):
			row = v.tabs[w-100]
		case w >= 1000 && w-1000 < uintptr(len(v.rows)):
			row = v.rows[w-1000]
		}
		if w == 0 || row.r.record != nil || row.r.period != nil || row.r.listButton() || v.homeControl(row.r) || row.r.summary != nil || row.r.powerButton() || row.r.badged() || row.r.capsule() || row.r.chatBubble() {
			var d powerDraw
			var copied uintptr
			if l != 0 && windows.ReadProcessMemory(windows.CurrentProcess(), l, (*byte)(unsafe.Pointer(&d)), unsafe.Sizeof(d), &copied) == nil && copied == unsafe.Sizeof(d) {
				if w == 0 && d.window != 0 {
					for _, c := range v.rows {
						if c.disclosure == d.window {
							ink := v.listBackdrop(&d, true)
							homeText(d.dc, v.glyph, ink, yn(c.r.routeOpen, "\ue70e", "\ue70d"), d.bounds, 0x25)
							return 1
						}
						if c.badge == d.window && c.r.hasDelay() {
							v.drawDelay(&d, c.r.detail)
							return 1
						}
					}
					break
				}
				if d.window == 0 || d.window != row.hwnd {
					break
				}
				if row.r.record != nil {
					v.drawRecord(&d, row)
				} else if v.homeControl(row.r) {
					v.drawHome(&d, row)
				} else if row.r.period != nil {
					v.drawPeriod(&d, row.r.period)
				} else if row.r.listButton() {
					v.layoutListRow(d.dc, int(d.bounds.right-d.bounds.left), row, &d)
				} else if row.r.summary != nil {
					v.layoutService(d.dc, int(d.bounds.right-d.bounds.left), row.r.summary, true, row.r.inCard())
				} else if row.r.chatBubble() {
					v.drawChatBubble(&d, row)
				} else if row.r.powerButton() {
					v.drawPower(&d, row)
				} else if row.r.capsule() {
					v.drawAction(&d, row)
				} else {
					v.drawBadged(&d, row)
				}
				return 1
			}
		}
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
	case 0x14: // WM_ERASEBKGND
		if v.brush != 0 || (hwnd == v.body && len(v.cardFrames) > 0) {
			var box rect
			getRect.Call(hwnd, uintptr(unsafe.Pointer(&box)))
			bg := v.brush
			if bg == 0 {
				bg, _, _ = user.NewProc("GetSysColorBrush").Call(5)
			}
			user.NewProc("FillRect").Call(w, uintptr(unsafe.Pointer(&box)), bg)
			if hwnd == v.body {
				v.drawCardFrames(w)
			}
			return 1
		}
	case 0x133, 0x138: // WM_CTLCOLOREDIT, WM_CTLCOLORSTATIC
		if l != 0 && l == v.feedbackLabel {
			const fill = 0x312a26
			gdi.NewProc("SetBkColor").Call(w, fill)
			gdi.NewProc("SetTextColor").Call(w, 0xffffff)
			gdi.NewProc("SetDCBrushColor").Call(w, fill)
			brush, _, _ := gdi.NewProc("GetStockObject").Call(18) // DC_BRUSH
			return brush
		}
		for _, row := range v.rows {
			if row.hwnd == l && row.r.inCard() {
				brush := v.colors.staticBrush(w, row.r.kind == "note")
				if row.r.detail == "plan-cost" {
					gdi.NewProc("SetTextColor").Call(w, v.colors.tint)
				}
				return brush
			}
			if row.hwnd == l && row.r.detail == "connection-online" {
				green := uintptr(0x698504)
				if v.theme == "dark" {
					green = 0x9bd36d
				}
				gdi.NewProc("SetTextColor").Call(w, green)
				if v.brush != 0 {
					gdi.NewProc("SetBkColor").Call(w, v.bg)
					return v.brush
				}
				gdi.NewProc("SetBkMode").Call(w, 1)
				brush, _, _ := user.NewProc("GetSysColorBrush").Call(5)
				return brush
			}
		}
		if v.brush != 0 {
			gdi.NewProc("SetTextColor").Call(w, v.fg)
			gdi.NewProc("SetBkColor").Call(w, v.bg)
			return v.brush
		}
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
	case 0x112: // WM_SYSCOMMAND
		if hwnd == v.window && (w&0xfff0 == 0xf030 || w&0xfff0 == 0xf000) {
			return 0
		}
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
					if (c.hwnd == l || c.badge == l || c.disclosure == l) && (c.y < v.pos || c.y+c.h > v.pos+int(box.bottom)) {
						v.pos = c.y - v.dp(22)
						v.layout()
						break
					}
				}
			}
		}
		return 0
	case 0x20A: // WM_MOUSEWHEEL
		v.w.rootScrolled()
		v.pos -= int(int16(w>>16)) * v.dp(65) / 120
		v.layout()
		v.recordPaging()
		return 0
	case 0x115: // WM_VSCROLL
		v.w.rootScrolled()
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
		v.recordPaging()
		return 0
	case 0x113: // WM_TIMER
		if w == homeTimer {
			v.animateHome()
			return 0
		}
		for i := range v.rows {
			c := &v.rows[i]
			if c.r.id == "checkout" && c.r.quoteExpired(time.Now()) && c.r.text != tr("刷新报价") {
				c.r.text = tr("刷新报价")
				winText(c.hwnd, c.r.text)
				user.NewProc("InvalidateRect").Call(c.hwnd, 0, 0)
			}
			if !c.r.started.IsZero() {
				label := c.r.powerCaption(time.Now())
				if label != c.caption {
					c.caption = label
					user.NewProc("InvalidateRect").Call(c.hwnd, 0, 0)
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
	defer func() {
		if v.brush != 0 {
			gdi.NewProc("DeleteObject").Call(v.brush)
		}
	}()
	dc, _, _ := getDC.Call(0)
	dpi, _, _ := gdi.NewProc("GetDeviceCaps").Call(dc, 88)
	releaseDC.Call(0, dc)
	if dpi >= 96 {
		v.dpi = int(dpi)
	}
	v.owner, _, _ = kernel.NewProc("GetModuleHandleW").Call(0)
	v.prepareLauncher()
	defer v.closeLauncher()
	cursor, _, _ := user.NewProc("LoadCursorW").Call(0, 32512)
	name := "FastCatNativeWindow"
	wc := class{icon: v.bigIcon, wndproc: windows.NewCallback(v.proc), instance: v.owner, cursor: cursor, background: 6, name: wide(name)}
	if h, _, e := user.NewProc("RegisterClassW").Call(uintptr(unsafe.Pointer(&wc))); h == 0 {
		return e
	}
	v.window = create(0, name, tr("快猫"), 0x02ca0000, 0, 0, v.owner)
	if v.window == 0 {
		return errors.New("Window creation failed")
	}
	send.Call(v.window, 0x80, 0, v.smallIcon) // WM_SETICON / ICON_SMALL
	send.Call(v.window, 0x80, 1, v.bigIcon)
	v.refreshFonts()
	defer v.releaseFonts()
	v.status = create(0, "STATIC", "", 0x50000080, v.window, 5, v.owner)
	send.Call(v.status, 0x30, v.font, 0)
	v.feedbackLabel = create(0x08000020, "STATIC", "", 0x40000281, v.window, 7, v.owner)
	send.Call(v.feedbackLabel, 0x30, v.font, 0)
	v.body = create(0x10000, name, "", 0x52200000, v.window, 6, v.owner)
	if v.body == 0 {
		return errors.New("Content area creation failed")
	}
	v.fixWindow()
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
