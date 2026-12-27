//go:build linux && !android

package main

import (
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"strconv"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
)

// Resolve only process-lifetime functions in the system GTK 4 library.
// All widget and main loop operations stay on the original OS thread.
type gtkUI struct {
	clockButton                                        uintptr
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
	buttonChild                                        func(uintptr, uintptr)
	click, close                                       uintptr
	newWindow                                          func() uintptr
	title                                              func(uintptr, string)
	size                                               func(uintptr, int32, int32)
	child, append, scroll                              func(uintptr, uintptr)
	present, destroy, unref                            func(uintptr)
	newBox                                             func(int32, int32) uintptr
	newScroll, newEntry, newPassword, provider, screen func() uintptr
	newLabel, newButton                                func(string) uintptr
	text, style, tip, placeholder, set                 func(uintptr, string)
	get                                                func(uintptr) string
	focusedWidget                                      func(uintptr) uintptr
	hasParent                                          func(uintptr, uintptr) int32
	selection                                          func(uintptr, *int32, *int32) int32
	selectText                                         func(uintptr, int32, int32)
	position                                           func(uintptr) int32
	align                                              func(uintptr, float32)
	width                                              func(uintptr, int32)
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
		"gtk_button_set_child": &g.buttonChild, "gtk_button_set_label": &g.buttonText,
		"gtk_progress_bar_new": &g.newProgress, "gtk_progress_bar_set_fraction": &g.fraction,
		"gdk_display_get_clipboard": &g.clipboard, "gdk_clipboard_set_text": &g.writeText,
		"gtk_window_is_active": &g.isActive, "gtk_init_check": &g.init, "gtk_window_new": &g.newWindow, "gtk_window_set_title": &g.title,
		"gtk_window_set_default_size": &g.size, "gtk_window_set_child": &g.child, "gtk_window_present": &g.present,
		"gtk_window_destroy": &g.destroy, "gtk_box_new": &g.newBox, "gtk_box_append": &g.append, "gtk_scrolled_window_new": &g.newScroll,
		"gtk_scrolled_window_set_child": &g.scroll, "gtk_label_new": &g.newLabel, "gtk_label_set_text": &g.text,
		"gtk_label_set_xalign": &g.align, "gtk_label_set_wrap": &g.wrap, "gtk_label_set_wrap_mode": &g.width,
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
	if g.init() == 0 {
		return errors.New("A graphical session is required")
	}
	style := g.provider()
	g.css(style, `
 .valid {color:`+fcSuccess+`;font-weight:600;}
 .pending {color:#c16a13;font-weight:600;}
 .workspace {padding: 18px 32px 28px;}
 .rail {padding: 24px 14px;min-width: 126px;background-color: alpha(@theme_fg_color,0.045);}
 .rail button {padding: 10px 14px;min-height:22px;}
 .hero {font-size:25px;font-weight:700;margin-bottom:6px;}
 .heading {font-size:17px;font-weight:600;margin-top:12px;}
 .note {color:alpha(@theme_fg_color,0.77);font-size:13px;}
 progressbar progress {background-color:`+fcBrand+`;border-radius:6px;}
 .delay {min-width:7em;}
 .status {color:alpha(@theme_fg_color,0.75);margin:6px 8px;min-height:20px;}
 .button,.primary {padding:8px 14px;min-height:24px;border-radius:12px;}
 .primary {font-weight:700;min-height:32px;background-image:none;background-color:`+fcBrand+`;color:white;}
 .primary:hover {background-color:#2645b0;}
 .form {padding:6px 12px;min-height:29px;border-radius:10px;}
 .preview {min-height:230px;margin:6px;}
 `, -1)
	g.install(g.screen(), style, 600)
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
func (g *gtkUI) button(parent uintptr, r item, selected bool) {
	w := g.newButton(r.text)
	if !r.started.IsZero() {
		g.clockButton = w
		g.clockRow = r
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
			if p.section == "support" && focus != 0 && (focus == field || g.hasParent(focus, field) != 0) {
				active = key
				if g.selection(field, &start, &end) == 0 {
					start = g.position(field)
					end = start
				}
			}
		}
	}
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
	g.horizontal(scroll, 1)
	g.vertical(scroll, 1)
	g.append(col, scroll)
	body := g.newBox(1, 10)
	g.content = body
	g.style(body, "workspace")
	g.clockButton = 0
	header := g.newBox(0, 12)
	g.horizontal(g.label(header, p.title, "hero"), 1)
	if p.shortcut.id != "" {
		g.button(header, p.shortcut, false)
	}
	g.append(body, header)
	for i, r := range p.rows {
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
			}
			g.style(field, "form")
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
					if r.detail == "brand" {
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
		default:
			g.label(body, r.text, r.kind)
		}
	}
	if g.retry != 0 && p.measuring {
		g.enable(g.retry, 0)
	}
	g.scroll(scroll, body)
	g.child(g.win, g.root)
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
		if g.clockButton != 0 {
			label := g.clockRow.clockLabel()
			if label != g.clockRow.text {
				g.clockRow.text = label
				g.buttonText(g.clockButton, label)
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
