//go:build linux && !android

package main

import (
	"errors"
	"fmt"
	"html"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
)

// Resolve only process-lifetime functions in the system GTK 4 library.
// All widget and main loop operations stay on the original OS thread.
type gtkUI struct {
	badges                                             badgeCounts
	bubbles                                            map[uintptr]uintptr
	visible                                            func(uintptr, int32)
	chatScroll                                         uintptr
	adjustment                                         func(uintptr) uintptr
	currentScroll, upperScroll, pageSize               func(uintptr) float64
	emojiIcon                                          func(uintptr, int32)
	palette                                            uintptr
	theme                                              string
	powerIcon                                          func(string) uintptr
	valign                                             func(uintptr, int32)
	halign                                             func(uintptr, int32)
	clockLabel                                         uintptr
	clockRow                                           item
	notify                                             gtkNotice
	newProgress                                        func() uintptr
	fraction                                           func(uintptr, float64)
	clipboard                                          func(uintptr) uintptr
	writeText                                          func(uintptr, string)
	isActive                                           func(uintptr) int32
	w                                                  *window
	win, notice, content, root                         uintptr
	id                                                 map[uintptr]string
	fields                                             map[string]uintptr
	delayLabels                                        map[string]uintptr
	retry                                              uintptr
	buttonText                                         func(uintptr, string)
	ellipsize                                          func(uintptr, int32)
	buttonChild                                        func(uintptr, uintptr)
	click, close                                       uintptr
	newWindow                                          func() uintptr
	title                                              func(uintptr, string)
	size                                               func(uintptr, int32, int32)
	child, append, scroll                              func(uintptr, uintptr)
	present, destroy, unref                            func(uintptr)
	newBox                                             func(int32, int32) uintptr
	newScroll, newEntry, newPassword, provider, screen func() uintptr
	newToggle                                          func(string) uintptr
	toggleGroup                                        func(uintptr, uintptr)
	setActiveToggle                                    func(uintptr, int32)
	newLabel, newButton                                func(string) uintptr
	markup, text, style, tip, placeholder, set         func(uintptr, string)
	get                                                func(uintptr) string
	focusedWidget                                      func(uintptr) uintptr
	hasParent                                          func(uintptr, uintptr) int32
	selection                                          func(uintptr, *int32, *int32) int32
	selectText                                         func(uintptr, int32, int32)
	position                                           func(uintptr) int32
	align                                              func(uintptr, float32)
	width, justify                                     func(uintptr, int32)
	horizontal, vertical, wrap, selectable, enable     func(uintptr, int32)
	init                                               func() int32
	signal                                             func(uintptr, string, uintptr, uintptr, uintptr, int32) uint64
	activateWidget, grabFocus                          func(uintptr) int32
	wake                                               func(uintptr)
	iteration                                          func(uintptr, int32) int32
	css                                                func(uintptr, string, int64)
	install                                            func(uintptr, uintptr, uint32)
	bytes                                              func(unsafe.Pointer, uintptr) uintptr
	texture                                            func(uintptr, uintptr) uintptr
	picture, iconPicture                               func(uintptr) uintptr
	iconSize                                           func(uintptr, int32)
	freeBytes                                          func(uintptr)
}

func (g *gtkUI) bind() error {
	lib, e := purego.Dlopen("libgtk-4.so.1", purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if e != nil {
		return errors.New("FastCat requires GTK 4.6 or later")
	}
	for k, f := range map[string]any{
		"gtk_widget_set_visible":       &g.visible,
		"gtk_image_new_from_icon_name": &g.powerIcon, "gtk_widget_set_halign": &g.halign, "gtk_widget_set_valign": &g.valign,
		"gtk_button_set_child": &g.buttonChild, "gtk_button_set_label": &g.buttonText,
		"gtk_progress_bar_new": &g.newProgress, "gtk_progress_bar_set_fraction": &g.fraction,
		"gdk_display_get_clipboard": &g.clipboard, "gdk_clipboard_set_text": &g.writeText,
		"gtk_window_is_active": &g.isActive, "gtk_init_check": &g.init, "gtk_window_new": &g.newWindow, "gtk_window_set_title": &g.title,
		"gtk_window_set_default_size": &g.size, "gtk_window_set_child": &g.child, "gtk_window_present": &g.present,
		"gtk_window_destroy": &g.destroy, "gtk_box_new": &g.newBox, "gtk_box_append": &g.append, "gtk_scrolled_window_new": &g.newScroll,
		"gtk_scrolled_window_get_vadjustment": &g.adjustment, "gtk_adjustment_get_value": &g.currentScroll, "gtk_adjustment_get_upper": &g.upperScroll, "gtk_adjustment_get_page_size": &g.pageSize,
		"gtk_scrolled_window_set_child": &g.scroll, "gtk_label_new": &g.newLabel, "gtk_label_set_markup": &g.markup, "gtk_label_set_text": &g.text,
		"gtk_label_set_ellipsize": &g.ellipsize, "gtk_label_set_xalign": &g.align, "gtk_label_set_wrap": &g.wrap, "gtk_label_set_wrap_mode": &g.width, "gtk_label_set_justify": &g.justify,
		"gtk_toggle_button_new_with_label": &g.newToggle, "gtk_toggle_button_set_group": &g.toggleGroup, "gtk_toggle_button_set_active": &g.setActiveToggle,
		"gtk_label_set_selectable": &g.selectable, "gtk_button_new_with_label": &g.newButton, "gtk_entry_new": &g.newEntry,
		"gtk_password_entry_new": &g.newPassword, "gtk_entry_set_placeholder_text": &g.placeholder,
		"gtk_window_get_focus": &g.focusedWidget, "gtk_widget_is_ancestor": &g.hasParent,
		"gtk_editable_get_selection_bounds": &g.selection, "gtk_editable_select_region": &g.selectText,
		"gtk_editable_get_position": &g.position,
		"gtk_editable_get_text":     &g.get, "gtk_editable_set_text": &g.set, "gtk_widget_set_tooltip_text": &g.tip,
		"gtk_widget_set_hexpand": &g.horizontal, "gtk_widget_set_vexpand": &g.vertical, "gtk_widget_set_sensitive": &g.enable,
		"gtk_widget_add_css_class": &g.style, "gtk_widget_activate": &g.activateWidget, "gtk_widget_grab_focus": &g.grabFocus, "g_signal_connect_data": &g.signal,
		"g_main_context_wakeup": &g.wake, "g_main_context_iteration": &g.iteration, "gtk_css_provider_new": &g.provider, "gtk_css_provider_load_from_data": &g.css,
		"gdk_display_get_default": &g.screen, "gtk_style_context_add_provider_for_display": &g.install, "g_object_unref": &g.unref,
		"g_bytes_new": &g.bytes, "g_bytes_unref": &g.freeBytes, "gdk_texture_new_from_bytes": &g.texture, "gtk_picture_new_for_paintable": &g.picture, "gtk_image_new_from_paintable": &g.iconPicture, "gtk_image_set_pixel_size": &g.iconSize,
	} {
		p, e := purego.Dlsym(lib, k)
		if e != nil {
			return fmt.Errorf("Missing GTK function %s", k)
		}
		purego.RegisterFunc(f, p)
	}
	// Some GTK versions do not provide the optional entry emoji affordance.
	if symbol, err := purego.Dlsym(lib, "gtk_entry_set_show_emoji_icon"); err == nil {
		purego.RegisterFunc(&g.emojiIcon, symbol)
	}
	if g.init() == 0 {
		return errors.New("A graphical session is required")
	}
	style := g.provider()
	g.css(style, `
 .unread {color:white;background-color:#cc1f36;border-radius:20px;font-size:12px;font-weight:700;min-width:10px;min-height:20px;padding:0 5px;}
 .valid {color:`+fcSuccess+`;font-weight:600;}
 .pending {color:#c16a13;font-weight:600;}
 .workspace {padding: 18px 32px 28px;}
 .rail {padding: 24px 14px;min-width: 126px;background-color: alpha(@theme_fg_color,0.045);}
 .rail button {padding: 10px 14px;min-height:22px;}
 .hero {font-size:25px;font-weight:700;margin-bottom:6px;}
 .heading {font-size:17px;font-weight:600;margin-top:12px;}
 .incoming, .outgoing {padding:10px 14px;border-radius:14px;}
 .incoming {margin-right:40px;background-color:alpha(@theme_fg_color,0.06);}
 .outgoing {margin-left:40px;background-color:alpha(@theme_selected_bg_color,0.18);}
 .messageInput {min-height:42px;border-radius:14px;}
 .note {color:alpha(@theme_fg_color,0.77);font-size:13px;}
 progressbar progress {background-color:`+fcBrand+`;border-radius:6px;}
 .delay {min-width:7em;}
 .planArea {min-height:56px;padding:8px 0;}
 .status {color:alpha(@theme_fg_color,0.75);margin:6px 8px;min-height:20px;}
 .button,.primary {padding:8px 14px;min-height:24px;border-radius:12px;}
 .primary {font-weight:700;min-height:32px;background-image:none;background-color:`+fcBrand+`;color:white;}
 .primary:hover {background-color:#2645b0;}
 .primary.power {min-width:142px;min-height:142px;padding:0;border-radius:999px;}
 .primary.power.live {background-color:#048569;}
 .primary.power.live:hover {background-color:#036f58;}
 .power label {font-variant-numeric:tabular-nums;}
 .form {padding:6px 12px;min-height:29px;border-radius:10px;}
 .preview {min-height:230px;margin:6px;}
 `, -1)
	g.install(g.screen(), style, 600)
	g.palette = g.provider()
	g.install(g.screen(), g.palette, 601)
	g.unref(g.palette)
	g.unref(style)
	g.win = g.newWindow()
	g.title(g.win, "FastCat")
	g.size(g.win, 840, 730)
	g.click = purego.NewCallback(func(widget, unused uintptr) {
		id, ok := g.id[widget]
		if !ok || g.w == nil {
			return
		}
		values := map[string]string{}
		for k, f := range g.fields {
			values[k] = g.get(f)
		}
		if text, ok := queryDraft(id, values); ok {
			if w := g.fields["text"]; w != 0 && text != "" {
				g.set(w, text)
				g.grabFocus(w)
				g.selectText(w, -1, -1)
			}
			return
		}
		g.w.send(id, values)
	})
	g.close = purego.NewCallback(func(widget, data uintptr) int32 {
		if g.w != nil {
			g.w.finish()
		}
		return 1
	})
	g.signal(g.win, "close-request", g.close, 0, 0, 0)
	return nil
}

// Only emit known Pango attributes. All user-supplied text is literal.
func planMarkup(r item, dark bool, trimBreak bool) string {
	var b strings.Builder
	sizes := [...]string{"", "200%", "170%", "145%", "123%", "107%", "92%"}
	for i, run := range r.runs {
		if trimBreak && i == len(r.runs)-1 {
			run.Text = strings.TrimSuffix(run.Text, "\n")
		}
		s := html.EscapeString(run.Text)
		if run.Bold {
			s = "<b>" + s + "</b>"
		}
		if run.Italic {
			s = "<i>" + s + "</i>"
		}
		if run.Heading > 0 && run.Heading < len(sizes) {
			s = `<span size="` + sizes[run.Heading] + `">` + s + "</span>"
		}
		if color := yn(dark, run.Dark, run.Light); color != "" {
			s = `<span foreground="` + html.EscapeString(color) + `">` + s + "</span>"
		}
		if run.Link != "" {
			s = `<a href="` + html.EscapeString(run.Link) + `">` + s + "</a>"
		}
		b.WriteString(s)
	}
	return b.String()
}

func (g *gtkUI) planDescription(parent uintptr, r item) {
	area := g.newBox(1, 0)
	g.style(area, "planArea")
	g.append(parent, area)
	block := g.newBox(1, 0)
	g.vertical(block, 1)
	g.valign(block, 3)
	g.append(area, block)
	for i := 0; i < len(r.runs); {
		j := i + 1
		for j < len(r.runs) && r.runs[j].Align == r.runs[i].Align {
			j++
		}
		group := r
		group.runs = r.runs[i:j]
		markup := planMarkup(group, g.theme == "dark", j < len(r.runs))
		label := g.label(block, "", "label")
		g.align(label, 0.5)
		g.justify(label, 2)
		g.markup(label, markup)
		i = j
	}
}

func (g *gtkUI) label(parent uintptr, text, style string) uintptr {
	w := g.newLabel(text)
	g.align(w, 0)
	g.wrap(w, 1)
	g.width(w, 2)
	if style != "" {
		g.style(w, style)
	}
	if style == "note" || style == "label" || style == "receipt" {
		g.selectable(w, 1)
	}
	g.append(parent, w)
	return w
}
func (g *gtkUI) setBubble(label uintptr, n int) {
	g.text(label, badgeText(n))
	if n > 0 {
		g.visible(label, 1)
	} else {
		g.visible(label, 0)
	}
}
func (g *gtkUI) button(parent uintptr, r item, selected bool) {
	w := g.newButton(r.text)
	if r.badged() {
		box := g.newBox(0, 8)
		title := g.newLabel(r.text)
		g.append(box, title)
		bubble := g.newLabel("")
		g.style(bubble, "unread")
		g.valign(bubble, 3)
		g.append(box, bubble)
		g.bubbles[w] = bubble
		g.setBubble(bubble, g.badges.count(r.id))
		g.buttonChild(w, box)
	}
	if r.detail == "tab-first" || r.detail == "tab-middle" || r.detail == "tab-last" {
		g.horizontal(w, 1)
	}
	if r.detail == "banner-title" {
		g.horizontal(w, 1)
		title := g.newLabel(r.text)
		g.align(title, 0)
		g.ellipsize(title, 3) // PANGO_ELLIPSIZE_END
		g.buttonChild(w, title)
		g.tip(w, r.text)
	}
	if r.powerButton() {
		g.halign(w, 3) // GTK_ALIGN_CENTER
		g.style(w, "power")
		g.tip(w, r.text)
		content := g.newBox(1, 7)
		g.valign(content, 3)
		icon := g.powerIcon("system-shutdown-symbolic")
		g.iconSize(icon, 48)
		g.append(content, icon)
		caption := r.powerCaption(time.Now())
		if caption != "" {
			text := g.newLabel(caption)
			g.append(content, text)
			if !r.started.IsZero() {
				g.style(w, "live")
				g.clockLabel, g.clockRow = text, r
				g.clockRow.text = caption
			}
		}
		g.buttonChild(w, content)
	}
	if r.id == "latency" {
		g.retry = w
	} else if r.hasDelay() {
		row := g.newBox(0, 12)
		g.horizontal(g.label(row, r.text, ""), 1)
		delay := g.label(row, r.detail, "delay")
		g.wrap(delay, 0)
		g.align(delay, 1)
		g.delayLabels[r.id] = delay
		g.buttonChild(w, row)
	}
	if r.kind == "nav" {
		g.style(w, "flat")
		if selected {
			g.style(w, "suggested-action")
		}
	} else {
		g.style(w, r.kind)
	}
	g.signal(w, "clicked", g.click, 0, 0, 0)
	g.id[w] = r.id
	g.append(parent, w)
}
func (g *gtkUI) copyText(value string) bool {
	c := g.clipboard(g.screen())
	if c == 0 {
		return false
	}
	g.writeText(c, value)
	return true
}

func (g *gtkUI) display(p page) {
	if !p.keep && p.delays == nil && g.theme != p.theme {
		g.theme = p.theme
		css := ""
		if g.theme != "" {
			bg, fg, card, muted := "#f4f6fb", "#16223a", "#ffffff", "#566982"
			if g.theme == "dark" {
				bg, fg, card, muted = "#10141d", "#edf2ff", "#1c2433", "#bbcae3"
			}
			css = fmt.Sprintf("window, .workspace { background-color:%s; color:%s; } button, entry, entry text { background-image:none; background-color:%s; color:%s; } .note, .status {color:%s;} .primary {background-color:%s;color:white;} button:hover {background-color:%s;color:white;}", bg, fg, card, fg, muted, fcBrand, fcBrand)
		}
		g.css(g.palette, css, -1)
	}
	if p.delays != nil {
		for id, label := range p.delays {
			if field := g.delayLabels[id]; field != 0 {
				g.text(field, label)
			}
		}
		if g.retry != 0 {
			g.buttonText(g.retry, retryText(p.measuring))
			g.enable(g.retry, map[bool]int32{true: 0, false: 1}[p.measuring])
		}
		return
	}
	if p.keep {
		if g.badges != p.badges {
			for w, label := range g.bubbles {
				g.setBubble(label, p.badges.count(g.id[w]))
			}
			g.badges = p.badges
		}
		g.text(g.notice, p.notice)
		return
	}
	draft := map[string]string{}
	var active string
	var start, end int32
	if p.relabel {
		focus := g.focusedWidget(g.win)
		for key, field := range g.fields {
			draft[key] = g.get(field)
			if (p.section == "support" || p.section == "toolLog") && focus != 0 && (focus == field || g.hasParent(focus, field) != 0) {
				active = key
				if g.selection(field, &start, &end) == 0 {
					start = g.position(field)
					end = start
				}
			}
		}
	}
	g.badges = p.badges
	g.bubbles = map[uintptr]uintptr{}
	g.id = map[uintptr]string{}
	g.fields = map[string]uintptr{}
	g.delayLabels = map[string]uintptr{}
	g.retry = 0
	g.root = g.newBox(0, 0)
	if len(p.tabs) > 0 {
		nav := g.newBox(1, 8)
		g.style(nav, "rail")
		g.label(nav, "FastCat", "heading")
		for _, r := range p.tabs {
			g.button(nav, r, r.id == p.tab())
		}
		g.append(g.root, nav)
	}
	col := g.newBox(1, 4)
	g.horizontal(col, 1)
	g.vertical(col, 1)
	g.append(g.root, col)
	g.notice = g.label(col, p.notice, "status")
	scroll := g.newScroll()
	g.chatScroll = 0
	if p.chat.Thread != "" {
		g.chatScroll = scroll
	}
	g.horizontal(scroll, 1)
	g.vertical(scroll, 1)
	g.append(col, scroll)
	body := g.newBox(1, 10)
	g.content = body
	g.style(body, "workspace")
	g.clockLabel = 0
	header := g.newBox(0, 12)
	g.horizontal(g.label(header, p.title, "hero"), 1)
	if p.shortcut.id != "" {
		g.button(header, p.shortcut, false)
	}
	g.append(body, header)
	for i, r := range p.rows {
		if r.detail == "device-name" && i+1 < len(p.rows) {
			row := g.newBox(0, 10)
			g.horizontal(g.label(row, r.text, "heading"), 1)
			g.button(row, p.rows[i+1], false)
			g.append(body, row)
			continue
		}
		if r.detail == "device-remove" {
			continue
		}
		if r.detail == "tab-first" && i+2 < len(p.rows) {
			tabs := g.newBox(0, 8)
			for _, tab := range p.rows[i : i+3] {
				g.button(tabs, tab, false)
			}
			g.append(body, tabs)
			continue
		}
		if r.detail == "tab-middle" || r.detail == "tab-last" {
			continue
		}
		if r.detail == "pair-left" || r.detail == "pair-right" || r.detail == "banner-title" || r.detail == "banner-close" {
			if (r.detail == "pair-left" || r.detail == "banner-title") && i+1 < len(p.rows) {
				if r.id == "routing-mode:rule" {
					pair := g.newBox(0, 0)
					g.style(pair, "linked")
					var first uintptr
					for _, mode := range p.rows[i : i+2] {
						w := g.newToggle(mode.text)
						if first == 0 {
							first = w
						} else {
							g.toggleGroup(w, first)
						}
						if mode.kind == "primary" {
							g.setActiveToggle(w, 1)
						}
						g.horizontal(w, 1)
						g.id[w] = mode.id
						g.signal(w, "clicked", g.click, 0, 0, 0)
						g.append(pair, w)
					}
					g.append(body, pair)
					continue
				}
				pair := g.newBox(0, 10)
				g.button(pair, r, false)
				g.button(pair, p.rows[i+1], false)
				g.append(body, pair)
			}
			continue
		}
		if r.id == "recover" && i > 0 && p.rows[i-1].id == "register" {
			continue
		}
		if r.id == "register" && i+1 < len(p.rows) && p.rows[i+1].id == "recover" {
			pair := g.newBox(0, 10)
			g.button(pair, r, false)
			g.button(pair, p.rows[i+1], false)
			g.append(body, pair)
			continue
		}
		switch r.kind {
		case "button", "primary":
			g.button(body, r, false)
		case "progress":
			bar := g.newProgress()
			pct, _ := strconv.Atoi(r.detail)
			g.fraction(bar, float64(pct)/100)
			g.append(body, bar)
		case "referral":
			row := g.newBox(0, 12)
			col := g.newBox(1, 3)
			g.horizontal(col, 1)
			g.label(col, r.text, "label")
			if r.detail != "" {
				g.label(col, r.detail, "note")
			}
			g.append(row, col)
			g.label(row, yn(r.id == "valid", tr("有效邀请"), tr("待首购")), r.id)
			g.append(body, row)
		case "password", "entry":
			g.label(body, r.text, "note")
			var field uintptr
			if r.kind == "password" {
				field = g.newPassword()
			} else {
				field = g.newEntry()
				g.placeholder(field, r.text)
				if r.detail != "" {
					g.set(field, r.detail)
				}
			}
			g.style(field, "form")
			if p.section == "support" && r.id == "text" {
				g.style(field, "messageInput")
				if g.emojiIcon != nil {
					g.emojiIcon(field, 1)
				}
			}
			g.tip(field, r.text)
			if p.relabel {
				g.set(field, draft[r.id])
			}
			g.fields[r.id] = field
			g.append(body, field)
		case "image":
			if len(r.image) > 0 && len(r.image) <= 1<<20 {
				b := g.bytes(unsafe.Pointer(&r.image[0]), uintptr(len(r.image)))
				runtime.KeepAlive(r.image)
				t := g.texture(b, 0)
				g.freeBytes(b)
				if t != 0 {
					var pic uintptr
					if r.detail == "speaker" {
						pic = g.iconPicture(t)
						g.iconSize(pic, 30)
						g.align(pic, 0)
					} else if r.detail == "brand" {
						pic = g.iconPicture(t)
						g.iconSize(pic, 76)
					} else {
						pic = g.picture(t)
						g.style(pic, "preview")
					}
					g.append(body, pic)
					g.unref(t)
				}
			}
		case "planText":
			g.planDescription(body, r)
		default:
			w := g.label(body, r.text, r.kind)
			if p.section == "support" && (r.kind == "label" || r.kind == "note") {
				if r.detail == "outgoing" {
					g.align(w, 1)
				} else if r.detail == "notice" {
					g.align(w, 0.5)
				}
				if r.kind == "label" && (r.detail == "incoming" || r.detail == "outgoing") {
					g.style(w, r.detail)
				}
			}
		}
	}
	if g.retry != 0 && p.measuring {
		g.enable(g.retry, 0)
	}
	g.scroll(scroll, body)
	g.child(g.win, g.root)
	if active == "" && p.chat.Thread != "" {
		active = "text"
		start = -1
		end = -1
	}
	if field := g.fields[active]; field != 0 {
		g.grabFocus(field)
		g.selectText(field, start, end)
	}
	if p.focus != "" {
		for w, id := range g.id {
			if id == p.focus {
				g.grabFocus(w)
				break
			}
		}
	}
}
func (g *gtkUI) atChatEnd() bool {
	if g.chatScroll == 0 {
		return true
	}
	adj := g.adjustment(g.chatScroll)
	return g.pageSize(adj) > 0 && g.upperScroll(adj)-g.pageSize(adj)-g.currentScroll(adj) < 28
}
func (g *gtkUI) running(on bool) {
	if on {
		g.enable(g.content, 0)
		g.text(g.notice, tr("正在处理…"))
	} else {
		g.enable(g.content, 1)
		g.text(g.notice, "")
	}
}
func (g *gtkUI) activate(action string, values map[string]string) bool {
	for k, v := range values {
		w := g.fields[k]
		if w == 0 {
			return false
		}
		g.set(w, v)
	}
	for w, id := range g.id {
		if id == action {
			return g.activateWidget(w) != 0
		}
	}
	return false
}
func (g *gtkUI) quit()   { g.w.finish() }
func (g *gtkUI) wakeUI() { g.wake(0) }

func runWindow(a *app) error {
	g := &gtkUI{}
	if e := g.bind(); e != nil {
		return e
	}
	g.w = newWindow(a, g)
	g.present(g.win)
	done := make(chan struct{})
	defer close(done)
	go func() {
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				g.wakeUI()
			}
		}
	}()
	for g.w.tick() {
		if g.clockLabel != 0 {
			label := g.clockRow.powerCaption(time.Now())
			if label != g.clockRow.text {
				g.clockRow.text = label
				g.text(g.clockLabel, label)
			}
		}
		g.w.focus(g.isActive(g.win) != 0)
		for n := 0; n < 64 && g.iteration(0, 0) != 0; n++ {
		}
		g.iteration(0, 1)
	}
	g.dropNotice()
	g.destroy(g.win)
	return g.w.failure
}
func openLink(url string) error {
	cmd := exec.Command("xdg-open", url)
	if e := cmd.Start(); e != nil {
		return e
	}
	go cmd.Wait()
	return nil
}
