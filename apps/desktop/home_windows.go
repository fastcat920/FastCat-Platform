package main

import (
	"math"
	"strconv"
	"strings"
	"time"
	"unsafe"
)

const homeTimer = 2

type winHome struct {
	header          int
	connecting      bool
	options         []homeOption
	slide, previous *homeSlide
	slideStart      time.Time
	winPalette
}

type winPalette struct {
	background, card, ink, secondary, tint, track uintptr
	contrast                                      bool
}

func (v *winUI) fixWindow() {
	var area rect
	if ok, _, _ := user.NewProc("SystemParametersInfoW").Call(0x30, 0, uintptr(unsafe.Pointer(&area)), 0); ok == 0 {
		w, _, _ := user.NewProc("GetSystemMetrics").Call(0)
		h, _, _ := user.NewProc("GetSystemMetrics").Call(1)
		area.right, area.bottom = int32(w), int32(h)
	}
	width, height := int(area.right-area.left), int(area.bottom-area.top)
	w, h := min(v.dp(desktopWidth), width), min(v.dp(desktopHeight), height)
	move(v.window, int(area.left)+(width-w)/2, int(area.top)+(height-h)/2, w, h)
}

func homeGlyph(size int) uintptr {
	font, _, _ := gdi.NewProc("CreateFontW").Call(uintptr(-size), 0, 0, 0, 400, 0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(wide("Segoe MDL2 Assets"))))
	return font
}

func (v *winUI) panelPalette() winPalette {
	h := winPalette{card: 0xfaf6f4, background: 0xffffff, ink: 0x3a2216, secondary: 0x826956, tint: fcBrandRef, track: 0xede6e1}
	if v.brush != 0 {
		h.background, h.card, h.ink = v.bg, 0xffffff, v.fg
	}
	if v.theme == "dark" {
		h.card, h.secondary, h.tint, h.track = 0x33241c, 0xe3cabb, 0xffc8af, 0x46342b
	}
	if v.records {
		h.card = colorRef(recordRGB("card", v.theme == "dark"))
		h.secondary = colorRef(recordRGB("muted", v.theme == "dark"))
		h.tint = colorRef(recordRGB("accent", v.theme == "dark"))
	}
	if highContrastEnabled() {
		h.contrast = true
		h.background, _, _ = user.NewProc("GetSysColor").Call(5)
		h.ink, _, _ = user.NewProc("GetSysColor").Call(8)
		h.track, _, _ = user.NewProc("GetSysColor").Call(13)
		h.secondary, h.tint, h.card = h.ink, h.ink, h.background
	}
	return h
}

func (v *winUI) makeHome(p page, add func(item)) {
	h := &winHome{slide: p.slide, options: p.more, winPalette: v.colors}
	v.home = h
	add(item{kind: "title", text: p.title, detail: "home-brand"})
	h.header = 1
	for _, r := range []item{p.shortcut, p.support, shortcut("@more", tr("更多"))} {
		if r.id == "" || (r.id == "@more" && len(p.more) == 0) {
			continue
		}
		r.detail = "home-tool"
		add(r)
		h.header++
	}
	if s := h.slide; s != nil {
		id := "noticeArticle:" + s.article.ID
		add(item{kind: "button", text: s.title(), id: id, detail: "home-title", homeCard: true})
		add(item{kind: "button", text: s.dateLabel(), id: "noticeAnnouncements", detail: "home-date", homeCard: true})
		add(item{kind: "button", text: s.text(), id: id, detail: "home-body", homeCard: true})
		if s.count > 1 {
			for i := 0; i < s.count; i++ {
				add(item{kind: "button", text: tr("公告") + " " + strconv.Itoa(i+1) + "/" + strconv.Itoa(s.count), id: "noticeRotate:" + strconv.Itoa(i), detail: "home-dot", homeCard: true})
			}
		}
	}
}

func (v *winUI) layoutHomeHeader(width, side int) int {
	size, gap := v.dp(fcHeightIcon), v.dp(10)
	x, right := side+v.dp(20), width-v.dp(20)
	allowance := max(1, right-x-(v.home.header-1)*(size+gap))
	logo := min(v.dp(156), allowance)
	for i, c := range v.rows[:v.home.header] {
		if i == 0 {
			move(c.hwnd, x, v.dp(10), logo, size)
		} else {
			move(c.hwnd, right-size-(v.home.header-i-1)*(size+gap), v.dp(10), size, size)
		}
	}
	move(v.status, x+logo, v.dp(18), max(1, allowance-logo), v.dp(29))
	return size + v.dp(20)
}

func (v *winUI) spaceHome(extra int) {
	// Give the gaps after the information, connection, mode and node the
	// same share of spare space. Grow into the viewport on smaller displays.
	step := 0
	for i := v.home.header; i < len(v.rows); i++ {
		c := &v.rows[i]
		if c.r.homeCard {
			step = 1
			continue
		}
		c.y += extra * step / 4
		if c.r.detail == "connection-status" || c.r.detail == "connection-online" {
			step = 2
		}
		if c.r.id == "routing-mode:global" {
			step = 3
		}
		if c.r.id == "lines" {
			step = 4
		}
	}
}

func (v *winUI) placeBulletin(c widget, x, width int) bool {
	top := c.y - v.pos
	dateWidth := min(v.sp(120), width/2)
	switch c.r.detail {
	case "home-title":
		move(c.hwnd, x, top, width-dateWidth, c.h)
	case "home-date":
		move(c.hwnd, x+width-dateWidth, top, dateWidth, c.h)
	case "home-dot":
		i, _ := strconv.Atoi(strings.TrimPrefix(c.r.id, "noticeRotate:"))
		step := v.dp(24)
		move(c.hwnd, x+(width-step*v.home.slide.count)/2+i*step, top, step, c.h)
	default:
		return false
	}
	return true
}

func (v *winUI) showHomeOptions(button uintptr) {
	h := v.home
	if h == nil || len(h.options) == 0 {
		return
	}
	menu, _, _ := user.NewProc("CreatePopupMenu").Call()
	if menu == 0 {
		return
	}
	defer user.NewProc("DestroyMenu").Call(menu)
	for i, option := range h.options {
		var flags uintptr
		if option.locked {
			flags |= 1
		} // MF_GRAYED
		if option.checked {
			flags |= 8
		} // MF_CHECKED
		if option.id == "home" && i > 0 {
			user.NewProc("AppendMenuW").Call(menu, 0x800, 0, 0)
		}
		name := strings.ReplaceAll(option.title, "&", "&&")
		user.NewProc("AppendMenuW").Call(menu, flags, uintptr(i+1), uintptr(unsafe.Pointer(wide(name))))
	}
	var box rect
	user.NewProc("GetWindowRect").Call(button, uintptr(unsafe.Pointer(&box)))
	// The native popup runs a nested message loop. A refresh may replace it.
	choice, _, _ := user.NewProc("TrackPopupMenu").Call(menu, 0x188, uintptr(box.right), uintptr(box.bottom), 0, v.window, 0)
	if v.home == h && choice > 0 && choice <= uintptr(len(h.options)) {
		option := h.options[choice-1]
		if !option.locked {
			v.w.send(option.id, nil)
		}
	}
}

func (v *winUI) startConnection() {
	if v.home == nil {
		return
	}
	v.home.connecting = true
	winText(v.status, "")
	v.beginMotion()
}

func (v *winUI) updateBulletin(s *homeSlide) {
	h := v.home
	if h == nil || h.slide == nil {
		return
	}
	if s.index != h.slide.index {
		h.previous = h.slide
		h.slideStart = time.Now()
	}
	h.slide = s
	for i := range v.rows {
		c := &v.rows[i]
		switch c.r.detail {
		case "home-title":
			c.r.text = s.title()
			c.r.id = "noticeArticle:" + s.article.ID
		case "home-date":
			c.r.text = s.dateLabel()
		case "home-body":
			c.r.text = s.text()
			c.r.id = "noticeArticle:" + s.article.ID
		default:
			continue
		}
		winText(c.hwnd, c.r.text)
	}
	v.beginMotion()
}

func (v *winUI) beginMotion() {
	var animate int32
	if ok, _, _ := user.NewProc("SystemParametersInfoW").Call(0x1042, 0, uintptr(unsafe.Pointer(&animate)), 0); ok != 0 && animate == 0 {
		v.home.previous = nil
		v.repaintMotion()
		return
	}
	v.repaintMotion()
	if v.home.connecting || v.home.previous != nil {
		user.NewProc("SetTimer").Call(v.window, homeTimer, 24, 0)
	}
}
func (v *winUI) animateHome() {
	h := v.home
	if h != nil {
		if h.previous != nil && time.Since(h.slideStart) >= 320*time.Millisecond {
			h.previous = nil
		}
		v.repaintMotion()
		if h.connecting || h.previous != nil {
			return
		}
	}
	user.NewProc("KillTimer").Call(v.window, homeTimer)
}
func (v *winUI) repaintMotion() {
	for _, c := range v.rows {
		if c.r.powerButton() || c.r.homeCard && v.home.slide != nil {
			user.NewProc("InvalidateRect").Call(c.hwnd, 0, 0)
		}
	}
}

func (v *winUI) homeControl(r item) bool {
	if v.home == nil {
		return false
	}
	return strings.HasPrefix(r.detail, "home-") || r.menuRow && r.id == "lines" || strings.HasPrefix(r.id, "routing-mode:")
}
func (h winPalette) staticBrush(dc uintptr, muted bool) uintptr {
	ink := h.ink
	if muted {
		ink = h.secondary
	}
	gdi.NewProc("SetTextColor").Call(dc, ink)
	gdi.NewProc("SetBkColor").Call(dc, h.card)
	gdi.NewProc("SetDCBrushColor").Call(dc, h.card)
	brush, _, _ := gdi.NewProc("GetStockObject").Call(18)
	return brush
}

func roundFill(dc uintptr, box rect, diameter int, color uintptr) {
	brush, _, _ := gdi.NewProc("GetStockObject").Call(18)
	pen, _, _ := gdi.NewProc("GetStockObject").Call(8)
	selectObject.Call(dc, brush)
	selectObject.Call(dc, pen)
	gdi.NewProc("SetDCBrushColor").Call(dc, color)
	if diameter <= 0 {
		user.NewProc("FillRect").Call(dc, uintptr(unsafe.Pointer(&box)), brush)
		return
	}
	gdi.NewProc("RoundRect").Call(dc, uintptr(box.left), uintptr(box.top), uintptr(box.right), uintptr(box.bottom), uintptr(diameter), uintptr(diameter))
}

func homeText(dc, font, ink uintptr, text string, box rect, flags uintptr) {
	selectObject.Call(dc, font)
	gdi.NewProc("SetBkMode").Call(dc, 1)
	gdi.NewProc("SetTextColor").Call(dc, ink)
	drawText.Call(dc, uintptr(unsafe.Pointer(wide(text))), ^uintptr(0), uintptr(unsafe.Pointer(&box)), flags|0x800|0x8000)
}

// Draw into the native controls, preserving accessible names, focus, and
// Win32 keyboard handling. Rectangles are in device pixels throughout.
func (v *winUI) drawHome(d *powerDraw, row widget) {
	dc, box, h := d.dc, d.bounds, v.home
	saved, _, _ := gdi.NewProc("SaveDC").Call(dc)
	defer gdi.NewProc("RestoreDC").Call(dc, saved)
	dp := func(n int) int32 { return int32(v.dp(n)) }
	mid := (box.top + box.bottom) / 2
	fill := h.background
	if row.r.homeCard {
		fill = h.card
	}
	roundFill(dc, box, 0, fill)
	surface := h.card
	if d.state&1 != 0 {
		surface = h.track
	}
	switch row.r.detail {
	case "home-brand":
		if row.bitmap != 0 {
			mem, _, _ := gdi.NewProc("CreateCompatibleDC").Call(dc)
			old, _, _ := selectObject.Call(mem, row.bitmap)
			size := uintptr(v.dp(36))
			gdi.NewProc("BitBlt").Call(dc, 0, uintptr(mid-dp(18)), size, size, mem, 0, 0, 0x00CC0020)
			selectObject.Call(mem, old)
			gdi.NewProc("DeleteDC").Call(mem)
		}
		box.left += dp(42)
		homeText(dc, v.bold, h.ink, row.r.text, box, 0x24)
	case "home-tool":
		roundFill(dc, box, v.dp(fcHeightIcon), surface)
		icon := "\ue712"
		if row.r.id == "inbox" {
			icon = "\ue7ed"
		} else if row.r.id == "support" {
			icon = "\ue7f6"
		}
		homeText(dc, v.glyph, h.ink, icon, box, 0x25)
		if label := badgeText(v.badges.count(row.r.id)); label != "" {
			pill := box
			pill.left = pill.right - int32(v.sp(16+(len(label)-1)*7))
			pill.bottom = pill.top + int32(v.sp(16))
			roundFill(dc, pill, v.sp(16), fcBrandRef)
			homeText(dc, v.small, 0xffffff, label, pill, 0x25)
		}
	case "home-dot":
		width := dp(6)
		if row.r.id == "noticeRotate:"+strconv.Itoa(h.slide.index) {
			width = dp(18)
			fill = h.tint
		} else {
			fill = h.track
		}
		x := (box.left + box.right - width) / 2
		roundFill(dc, rect{x, mid - dp(3), x + width, mid + dp(3)}, v.dp(6), fill)
	case "home-title", "home-date", "home-body":
		if h.previous == nil {
			v.drawSlide(dc, box, row.r.detail, h.slide)
		} else {
			p := min(1, float64(time.Since(h.slideStart))/float64(320*time.Millisecond))
			step := box.right + dp(16)
			if h.slide.index < h.previous.index && !(h.slide.index == 0 && h.previous.index == h.slide.count-1) {
				step = -step
			}
			x := int32(math.Round(float64(step) * math.Pow(1-p, 3)))
			offset := func(dx int32) rect { r := box; r.left += dx; r.right += dx; return r }
			v.drawSlide(dc, offset(x-step), row.r.detail, h.previous)
			v.drawSlide(dc, offset(x), row.r.detail, h.slide)
		}
	default:
		if row.r.menuRow {
			roundFill(dc, box, v.dp(48), surface)
			icon := rect{dp(16), mid - dp(18), dp(52), mid + dp(18)}
			roundFill(dc, icon, v.dp(36), h.track)
			homeText(dc, v.glyph, h.tint, "\ue774", icon, 0x25)
			arrow := rect{box.right - dp(34), box.top, box.right - dp(10), box.bottom}
			homeText(dc, v.bold, h.secondary, "›", arrow, 0x25)
			box.left, box.right = dp(64), arrow.left-dp(4)
			if row.r.detail != "" {
				tag := rect{box.right - int32(v.sp(76)), mid - int32(v.sp(12)), box.right, mid + int32(v.sp(12))}
				roundFill(dc, tag, v.sp(24), h.track)
				homeText(dc, v.small, h.ink, row.r.detail, tag, 0x25)
				box.right = tag.left - dp(8)
			}
			box.top, box.bottom = mid-int32(v.sp(20)), mid
			homeText(dc, v.small, h.secondary, row.r.text, box, 0x24)
			box.top, box.bottom = mid, mid+int32(v.sp(22))
			homeText(dc, v.homeFont, h.tint, row.r.value, box, 0x24)
		} else {
			track := box
			if row.r.detail == "pair-left" {
				track.right += dp(24)
			} else {
				track.left -= dp(24)
			}
			roundFill(dc, track, int(box.bottom), h.track)
			ink := h.secondary
			if row.r.kind == "primary" {
				pad := dp(2)
				roundFill(dc, rect{pad, pad, box.right - pad, box.bottom - pad}, int(box.bottom), h.card)
				ink = h.ink
			}
			homeText(dc, v.homeFont, ink, row.r.text, box, 0x25)
		}
	}
	if d.state&0x10 != 0 {
		user.NewProc("DrawFocusRect").Call(dc, uintptr(unsafe.Pointer(&d.bounds)))
	}
}

func (v *winUI) drawSlide(dc uintptr, b rect, part string, s *homeSlide) {
	h := v.home
	dp := func(n int) int32 { return int32(v.dp(n)) }
	switch part {
	case "home-title":
		ico := rect{b.left, b.top + dp(3), b.left + dp(26), b.top + dp(29)}
		roundFill(dc, ico, v.dp(26), h.track)
		tint := h.tint
		if s.article.Level == "urgent" {
			tint = fcAttentionRef
		}
		homeText(dc, v.glyph, tint, "\ue767", ico, 0x25)
		if s.fresh() {
			roundFill(dc, rect{ico.right - dp(8), ico.top, ico.right, ico.top + dp(8)}, v.dp(8), fcAttentionRef)
		}
		b.left += dp(34)
		homeText(dc, v.homeFont, h.ink, s.title(), b, 0x24)
	case "home-date":
		homeText(dc, v.small, h.secondary, s.dateLabel(), b, 0x26)
	case "home-body":
		homeText(dc, v.detailFont, h.secondary, s.text(), b, 0x10)
	}
}

// Retain the same inner diameter before and after connecting. Reserve
// the outside space for a soft shadow, or two lighter connected halos.
func (v *winUI) drawPower(d *powerDraw, row widget) {
	dc := d.dc
	saved, _, _ := gdi.NewProc("SaveDC").Call(dc)
	bg := v.brush
	if bg == 0 {
		bg, _, _ = user.NewProc("GetSysColorBrush").Call(5)
	}
	user.NewProc("FillRect").Call(dc, uintptr(unsafe.Pointer(&d.bounds)), bg)
	side := int(d.bounds.right)
	center := side / 2
	inner := side * 128 / homePowerSize
	ring := func(diameter, dy int, color uintptr) {
		edge := int32((side - diameter) / 2)
		end := edge + int32(diameter)
		roundFill(dc, rect{edge, edge + int32(dy), end, end + int32(dy)}, diameter, color)
	}
	fill, ink := uintptr(0xf5e8e1), uintptr(0x6e4f3d)
	dark := v.theme == "dark"
	if dark {
		fill, ink = 0x5c4538, 0xffffff
	}
	if row.r.id == "disconnect" {
		outer, middle := uintptr(0xf9f4f2), uintptr(0xf0e4dc)
		if dark {
			outer, middle = 0x281c14, 0x35261b
		}
		ring(side, 0, outer)
		ring((side+inner)/2, 0, middle)
		fill, ink = fcBrandRef, 0xffffff
	} else {
		shadow := []uintptr{0xfcf9f8, 0xf9f4f1, 0xf6eeea, 0xf2e6e1}
		if dark {
			shadow = []uintptr{0x241911, 0x281d14, 0x302318, 0x37291c}
		}
		for i, tone := range shadow {
			ring(inner+v.dp(24-6*i), v.dp(5), tone)
		}
	}
	if d.state&1 != 0 {
		fill = (fill&0xfefefe)>>1 + (fill&0xfcfcfc)>>2 + (fill&0xf8f8f8)>>3
	}
	ring(inner, 0, fill)
	caption := row.r.powerCaption(time.Now())
	connecting := v.home != nil && v.home.connecting && row.r.id == "connect"
	if connecting {
		caption = tr("连接中···")
	}
	x, y := center, center
	if caption != "" {
		y -= v.dp(13)
	}
	r := side / 9
	pen, _, _ := gdi.NewProc("CreatePen").Call(0, uintptr(v.dp(4)), ink)
	selectObject.Call(dc, pen)
	if connecting {
		angle := float64(time.Now().UnixMilli()%960) * 2 * math.Pi / 960
		arc := func(a float64) (uintptr, uintptr) {
			return uintptr(x + int(float64(r)*math.Cos(a))), uintptr(y + int(float64(r)*math.Sin(a)))
		}
		ax, ay := arc(angle)
		bx, by := arc(angle + math.Pi/2)
		gdi.NewProc("Arc").Call(dc, uintptr(x-r), uintptr(y-r), uintptr(x+r), uintptr(y+r), ax, ay, bx, by)
	} else {
		gdi.NewProc("Arc").Call(dc, uintptr(x-r), uintptr(y-r), uintptr(x+r), uintptr(y+r), uintptr(x-r/2), uintptr(y-r), uintptr(x+r/2), uintptr(y-r))
		gdi.NewProc("MoveToEx").Call(dc, uintptr(x), uintptr(y-r-r/5), 0)
		gdi.NewProc("LineTo").Call(dc, uintptr(x), uintptr(y+r/8))
	}
	if caption != "" {
		box := d.bounds
		box.top, box.bottom = box.bottom*55/100, box.bottom*79/100
		homeText(dc, v.detailFont, ink, caption, box, 0x25)
	}
	if d.state&0x10 != 0 {
		user.NewProc("DrawFocusRect").Call(dc, uintptr(unsafe.Pointer(&d.bounds)))
	}
	gdi.NewProc("RestoreDC").Call(dc, saved)
	deleteObject.Call(pen)
}
