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
	gtkHome
	gtkPresentation
	gtkRecords
	chatPicker
	checks                                             map[string]uintptr
	newCheck                                           func(string) uintptr
	checked                                            func(uintptr) int32
	setCheck                                           func(uintptr, int32)
	forgot                                             uintptr
	badges                                             badgeCounts
	bubbles                                            map[uintptr]uintptr
	visible                                            func(uintptr, int32)
	chatScroll, scrollChanged                          uintptr
	firstChild                                         func(uintptr) uintptr
	remove                                             func(uintptr, uintptr)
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
	feedbackLabel                                      uintptr
	newOverlay                                         func() uintptr
	overlayContent, addOverlay                         func(uintptr, uintptr)
	canTarget, focusable, bottomMargin                 func(uintptr, int32)
	win, notice, content, root, column                 uintptr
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
	requestSize                                        func(uintptr, int32, int32)
	newBox                                             func(int32, int32) uintptr
	homogeneous                                        func(uintptr, int32)
	newScroll, newEntry, newPassword, provider, screen func() uintptr
	newToggle                                          func(string) uintptr
	toggleGroup                                        func(uintptr, uintptr)
	setActiveToggle                                    func(uintptr, int32)
	newLabel, newButton                                func(string) uintptr
	markup, text, style, tip, placeholder, set         func(uintptr, string)
	get                                                func(uintptr) string
	setWindowFocus                                     func(uintptr, uintptr)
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
	emitClicked                                        func(uintptr, string)
	isSensitive, grabFocus                             func(uintptr) int32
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
	if ptr, err := purego.Dlsym(lib, "gdk_display_beep"); err == nil {
		purego.RegisterFunc(&g.notify.beep, ptr)
	}
	for k, f := range map[string]any{
		"gtk_file_chooser_native_new": &g.chooseImage, "gtk_native_dialog_show": &g.showPicker,
		"gtk_file_chooser_get_file": &g.selectedImage, "gtk_file_filter_new": &g.newImageFilter,
		"gtk_file_filter_add_mime_type": &g.filterMime, "gtk_file_chooser_add_filter": &g.attachFilter,
		"g_file_get_path": &g.getImagePath, "g_free": &g.freeImagePath,
		"gtk_widget_get_first_child": &g.firstChild, "gtk_box_remove": &g.remove,
		"gtk_overlay_new": &g.newOverlay, "gtk_overlay_set_child": &g.overlayContent, "gtk_overlay_add_overlay": &g.addOverlay,
		"gtk_widget_set_can_target": &g.canTarget, "gtk_widget_set_focusable": &g.focusable, "gtk_widget_set_margin_bottom": &g.bottomMargin,
		"gtk_widget_set_visible":       &g.visible,
		"gtk_image_new_from_icon_name": &g.powerIcon, "gtk_widget_set_halign": &g.halign, "gtk_widget_set_valign": &g.valign,
		"gtk_button_set_child": &g.buttonChild, "gtk_button_set_label": &g.buttonText,
		"gtk_progress_bar_new": &g.newProgress, "gtk_progress_bar_set_fraction": &g.fraction,
		"gdk_display_get_clipboard": &g.clipboard, "gdk_clipboard_set_text": &g.writeText,
		"gtk_window_is_active": &g.isActive, "gtk_init_check": &g.init, "gtk_window_new": &g.newWindow, "gtk_window_set_title": &g.title,
		"gtk_window_set_default_size": &g.size, "gtk_window_set_child": &g.child, "gtk_window_present": &g.present,
		"gtk_window_destroy": &g.destroy, "gtk_box_new": &g.newBox, "gtk_box_set_homogeneous": &g.homogeneous, "gtk_box_append": &g.append, "gtk_scrolled_window_new": &g.newScroll,
		"gtk_scrolled_window_get_vadjustment": &g.adjustment, "gtk_adjustment_get_value": &g.currentScroll, "gtk_adjustment_get_upper": &g.upperScroll, "gtk_adjustment_get_page_size": &g.pageSize,
		"gtk_scrolled_window_set_child": &g.scroll, "gtk_label_new": &g.newLabel, "gtk_label_set_markup": &g.markup, "gtk_label_set_text": &g.text,
		"gtk_label_set_ellipsize": &g.ellipsize, "gtk_label_set_xalign": &g.align, "gtk_label_set_wrap": &g.wrap, "gtk_label_set_wrap_mode": &g.width, "gtk_label_set_justify": &g.justify,
		"gtk_check_button_new_with_label": &g.newCheck, "gtk_check_button_get_active": &g.checked, "gtk_check_button_set_active": &g.setCheck,
		"gtk_toggle_button_new_with_label": &g.newToggle, "gtk_toggle_button_set_group": &g.toggleGroup, "gtk_toggle_button_set_active": &g.setActiveToggle,
		"gtk_label_set_selectable": &g.selectable, "gtk_button_new_with_label": &g.newButton, "gtk_entry_new": &g.newEntry,
		"gtk_password_entry_new": &g.newPassword, "gtk_entry_set_placeholder_text": &g.placeholder,
		"gtk_window_set_focus": &g.setWindowFocus, "gtk_window_get_focus": &g.focusedWidget, "gtk_widget_is_ancestor": &g.hasParent,
		"gtk_editable_get_selection_bounds": &g.selection, "gtk_editable_select_region": &g.selectText,
		"gtk_editable_get_position": &g.position,
		"gtk_editable_get_text":     &g.get, "gtk_editable_set_text": &g.set, "gtk_widget_set_tooltip_text": &g.tip,
		"gtk_widget_set_hexpand": &g.horizontal, "gtk_widget_set_vexpand": &g.vertical, "gtk_widget_set_sensitive": &g.enable,
		"gtk_widget_set_size_request": &g.requestSize,
		"gtk_widget_add_css_class":    &g.style, "gtk_widget_is_sensitive": &g.isSensitive, "g_signal_emit_by_name": &g.emitClicked, "gtk_widget_grab_focus": &g.grabFocus, "g_signal_connect_data": &g.signal,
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
	if err := g.bindPresentation(lib); err != nil {
		return err
	}
	g.setProgramName("fastcat")
	if g.init() == 0 {
		return errors.New("A graphical session is required")
	}
	g.bindHome(lib)
	g.bindRecords(lib)
	g.installTextScale()
	style := g.provider()
	g.css(style, `
 .planCard {padding:14px;}
 .planCard .heading {margin-top:0;}
 .planCost {font-size:1.32em;color:mix(@theme_fg_color,#4566ae,0.65);font-weight:700;}
 .serviceCard entry {border-radius:12px;min-height:36px;}
 .serviceCard switch:checked {background-color:#4566ae;}
 .unread {color:white;background-color:`+fcBrand+`;border-radius:20px;font-size:0.8571em;font-weight:700;min-width:10px;min-height:20px;padding:0 5px;}
 .unread.rootUnread {background-color:`+fcAttention+`;}
 .valid {color:`+fcSuccess+`;font-weight:600;}
 .pending {color:#c16a13;font-weight:600;}
 .workspace {padding: 18px 32px 28px;}
 .serviceCard {padding:14px 16px;}
 .serviceCard.menuGroup {padding:5px 10px;}
 .serviceCard button.menuRow, .serviceCard button.routeRow, .serviceCard button.periodRow, .serviceCard button.delay {background:none;box-shadow:none;text-shadow:none;color:inherit;border:none;padding:6px 10px;border-radius:14px;}
 .serviceCard button.menuRow:hover, .serviceCard button.routeRow:hover, .serviceCard button.periodRow:hover, .serviceCard button.delay:hover {background-color:rgba(69,102,174,0.10);color:inherit;}
 .serviceCard button.menuRow:active, .serviceCard button.routeRow:active, .serviceCard button.periodRow:active {background-color:rgba(69,102,174,0.19);}
 .menuMark {padding:6px;border-radius:8px;color:white;background-color:#4566ae;}
 .menuMark.blue {background-color:#297bd9;} .menuMark.green {background-color:#12895b;} .menuMark.orange {background-color:#ce6a0a;}
 .menuMark.gray {background-color:#6c7280;} .menuMark.indigo {background-color:#5958bf;} .menuMark.red {background-color:#ce4251;}
 .periodDiscount {font-size:0.88em;font-weight:700; background-color:#4566ae;color:white;padding:2px 7px;border-radius:20px;}
 .routeRow.selected label {font-weight:700;}
 .serviceCard .delay {font-weight:600;}
 .serviceCard .delay.good {color:mix(@theme_fg_color,#159863,0.7);}
 .serviceCard .delay.slow {color:mix(@theme_fg_color,#d28219,0.7);}
 .serviceCard .delay.failed {color:mix(@theme_fg_color,#de434b,0.7);}
 .serviceCard .heading {margin-top:0;font-size:1.0714em;}
 .serviceCard .metric {background:transparent;padding:4px;}
 .serviceTitle {font-weight:600;}
 .serviceTag {font-size:0.9em;font-weight:600;padding:4px 10px;border-radius:30px;background-color:alpha(@theme_fg_color,0.09);}
 .serviceTag.success {background-color:rgba(34,163,104,0.16);color:mix(@theme_fg_color,#16965d,0.60);}
 .serviceTag.warning {background-color:rgba(205,133,22,0.16);color:mix(@theme_fg_color,#c9780a,0.60);}
 .serviceTag.failure {background-color:rgba(220,64,64,0.14);color:mix(@theme_fg_color,#d23f3f,0.60);}
 .serviceValue {font-weight:700;color:mix(@theme_fg_color,`+fcBrand+`,0.55);}
 .guideMark {font-size:1.2em;padding:8px;border-radius:10px;background-color:rgba(69,102,174,0.13);}
 .workspace .menuRow, .workspace .periodRow {border-radius:14px;box-shadow:none;padding:9px 15px;}
 .menuRow .arrow {opacity:0.63;font-size:1.4286em;}
 .menuRow .value {opacity:0.82;}
 .workspace .periodRow:checked {border-color:`+fcBrand+`;background-image:none;background-color:rgba(69,102,174,0.12);}
 .periodRow .price {font-weight:700;font-size:1.0714em;}
 .choiceMark {min-width:18px;min-height:18px;border:2px solid alpha(currentColor,0.42);border-radius:50%;}
 .choiceMark.chosen {background-color:#4566ae;border-color:#4566ae;color:white;}
 .periodRow .secondary {font-size:0.9286em;opacity:0.8;}
 .checkoutAction {margin:8px 24px 16px;}
 .rail {padding: 24px 14px;min-width: 150px;background-color: alpha(@theme_fg_color,0.045);}
 .rail button {padding: 10px 14px;min-height:22px;border-radius:12px;}
 .rail button.suggested-action {background-image:none;background-color:`+fcBrand+`;color:white;}
 .wordmark {font-weight:700;font-size:1.2857em;}

 .hero {font-size:1.7857em;font-weight:700;margin-bottom:6px;}
 .metric {background-color:alpha(@theme_fg_color,0.055);border-radius:12px;padding:12px 4px;}
 .metricValue {font-size:1.0714em;font-weight:600;}
 .heading {font-size:1.2143em;font-weight:600;margin-top:12px;}
 .incoming, .outgoing {padding:10px 14px;border-radius:14px;}
 .incoming {margin-right:40px;background-color:alpha(@theme_fg_color,0.06);}
 .outgoing {margin-left:40px;background-color:alpha(@theme_selected_bg_color,0.18);}
 .incoming.end {border-bottom-left-radius:3px;}
 .outgoing.end {border-bottom-right-radius:3px;}
 .tailIn {background-image:linear-gradient(to bottom right, transparent 49%, alpha(@theme_fg_color,0.06) 51%);}
 .tailOut {background-image:linear-gradient(to bottom left, transparent 49%, alpha(@theme_selected_bg_color,0.18) 51%);}
 .messageInput {min-height:42px;border-radius:14px;}
 .note {color:alpha(@theme_fg_color,0.77);font-size:0.9286em;}
 progressbar progress {background-color:`+fcBrand+`;border-radius:6px;}
 .delay {min-width:7em;}
 .planArea {padding:8px 0;}
 .feedback {color:white;background-color:rgba(38,42,49,0.96);border-radius:20px;padding:10px 18px;border:1px solid rgba(255,255,255,0.24);}
 .status {color:alpha(@theme_fg_color,0.75);margin:6px 8px;min-height:20px;}
 .button,.primary {padding:4px 14px;min-height:20px;border-radius:14px;box-shadow:none;}
 .primary {font-weight:700;background-image:none;background-color:`+fcBrand+`;color:white;}
 .primary:hover {background-color:#3c5999;}
 button.capsule {border-radius:999px;background-image:none;font-weight:600;text-shadow:none;}
 .button.capsule {color:mix(@theme_fg_color, `+fcBrand+`,0.42);background-color:rgba(69,102,174,0.13);border-color:transparent;}
 .button.capsule:hover {background-color:rgba(69,102,174,0.23);}
 button.capsule.dangerAction {color:mix(@theme_fg_color,#ef2639,0.66);background-color:rgba(222,42,60,0.12);border-color:transparent;}
 button.capsule.dangerAction:hover {background-color:rgba(222,42,60,0.2);}
 button.capsule:active {box-shadow:inset 0 0 0 100px rgba(0,0,0,0.10);}
 button.capsule:focus-visible {outline:2px solid `+fcBrand+`;outline-offset:2px;}
 .workspace.homeBody {padding: 10px 0 2px;}
 .homeHeader {margin:12px 24px 0;}
 .homeOptions {padding:10px;}
 .homeHeader .homeTool, .homeHeader .homeTool > button {padding:0;border-radius:999px;min-width:38px;min-height:38px;box-shadow:none;}
 .homeHeader .homeTool > button {border-width:1px;}
 .homeHeader .unread {min-width:9px;min-height:16px;font-size:0.75em;padding:0 4px;}
 .homeInfo {padding:10px 16px;}
 .homeInfo, .workspace .menuRow.node, .workspace .serviceCard, .workspace .planCard {border-radius:24px;background:mix(@theme_bg_color,@theme_base_color,0.96);border:none;box-shadow:0 2px 7px rgba(0,0,0,0.045);}
 .workspace .menuRow.node {padding:6px 16px;border-radius:24px;}
 .workspace .menuRow.node:hover {background-color:mix(@theme_base_color,#4566ae,0.08);}
 .homeInfo .heading, .bulletinTitle, .homeBody .heading.connection {font-size:1.0714em;font-weight:700;margin-top:0;}
 .homeBody .heading.connection {margin-top:10px;}
 .homeInfo .label,.homeInfo .note,.bulletinBody,.power label {font-size:0.9286em;}
 .homeInfo .bulletin {padding:0;min-width:0;min-height:0;background:none;border:none;box-shadow:none;text-shadow:none;color:inherit;}
 .homeInfo .bulletin:hover {color:mix(@theme_fg_color,#4566ae,0.7);}
 .homeInfo .bulletinBody {opacity:0.78;margin-top:5px;}
 .homeInfo .bulletinDate,.nodeTitle {font-size:0.8571em;opacity:0.78;}
 .homeInfo .noticeIcon,.globe {color:mix(@theme_fg_color,#4566ae,0.80);background-color:rgba(69,102,174,0.09);border-radius:99px;padding:5px;}
 .globe {padding:9px;}
 .homeInfo .noticeIcon.urgent {color:#dc3647;background-color:rgba(220,54,71,0.09);}
 .homeInfo .noticeDot {background:#cc1f36;border-radius:99px;min-width:8px;min-height:8px;}
 .homeInfo .dot {min-width:22px;min-height:22px;background:none;border:none;padding:0;box-shadow:none;}
 .homeInfo .pill {min-width:6px;min-height:6px;border-radius:999px;padding:0;background:alpha(@theme_fg_color,0.22);box-shadow:none;border:none;transition: min-width 320ms ease-out, background-color 320ms ease-out;}
 .homeInfo .pill.active {min-width:18px;background:#4566ae;}
 .nodeName {font-weight:600;color:mix(@theme_fg_color,#4566ae,0.80);}
 .homeDelay {padding:4px 8px;border-radius:16px;background-color:alpha(@theme_fg_color,0.08);font-size:0.8571em;}
 .homeModes {background-color:alpha(@theme_fg_color,0.08);border-radius:24px;padding:2px;}
 .homeModes .mode {background:none;color:alpha(@theme_fg_color,0.68);padding:0 10px;border-radius:22px;font-weight:600;border:none;box-shadow:none;text-shadow:none;}
 .homeModes .mode:hover {background-color:alpha(@theme_fg_color,0.05);}
 .homeModes .mode:checked {background-color:@theme_base_color;color:@theme_fg_color;box-shadow:0 1px 3px rgba(0,0,0,0.10);}
 .primary.power {padding:0;border:none;margin:19px 0;min-width:128px;min-height:128px;border-radius:999px;text-shadow:none;}
 .primary.power {background:#e1e8f5;color:#3d4f6e;box-shadow:0 5px 15px rgba(69,102,174,0.23);}
 .primary.power:hover {background-color:#d8e2f3;}
 .primary.power:active {background-color:#cdd9ec;}
 .primary.power.live {background:#4566ae;color:white;box-shadow:0 0 0 8px rgba(69,102,174,0.13),0 0 0 18px rgba(69,102,174,0.07);}
 .primary.power.live:hover {background-color:#3c5999;}
 .power label {font-variant-numeric:tabular-nums;font-weight:600;}
 .homeBody .primary.power:disabled {opacity:1;}
 .form {padding:6px 12px;min-height:29px;border-radius:10px;}
 .preview {min-height:230px;margin:6px;}
 `, -1)
	g.install(g.screen(), style, 600)
	g.palette = g.provider()
	g.install(g.screen(), g.palette, 601)
	records := g.provider()
	g.css(records, recordCSS(), -1)
	g.install(g.screen(), records, 602)
	g.unref(records)
	g.unref(g.palette)
	g.unref(style)
	g.win = g.newWindow()
	g.title(g.win, tr("快猫"))
	g.iconName(g.win, "fastcat")
	g.fixWindow()
	g.scrollChanged = purego.NewCallback(func(adj, _ uintptr) {
		if g.w != nil && g.plans.scroll != 0 && g.adjustment(g.plans.scroll) == adj {
			g.w.rootScrolled()
		}
	})
	g.forgot = purego.NewCallback(func(w, unused uintptr) {
		if g.w != nil && g.checked(w) == 0 {
			g.w.send("forget-login", nil)
		}
	})
	g.onPhotoResponse = purego.NewCallback(g.photoResponse)
	g.click = purego.NewCallback(func(widget, unused uintptr) {
		id, ok := g.id[widget]
		if !ok || g.w == nil {
			return
		}
		if pop := g.home.popover; pop != 0 && g.hasParent(widget, pop) != 0 {
			g.popdown(pop)
		}
		if id == "chat-photo" {
			g.openPhoto()
			return
		}
		if strings.HasPrefix(id, "@tab:") {
			g.w.send(id, nil)
			return
		}
		values := map[string]string{}
		for id, c := range g.checks {
			if g.checked(c) != 0 {
				values[id] = "yes"
			}
		}
		for k, f := range g.fields {
			values[k] = g.readField(k, f)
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
	if r.detail != "article" {
		g.vertical(area, 1)
		g.style(area, "planArea")
		g.requestSize(area, -1, fcHeightDescription)
	}
	g.append(parent, area)
	block := g.newBox(1, 0)
	if r.detail != "article" {
		g.vertical(block, 1)
		g.valign(block, 3)
		g.halign(block, 3) // GTK_ALIGN_CENTER keeps the widest paragraph as the natural width.
	}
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
		switch r.runs[i].Align {
		case "center":
			g.align(label, 0.5)
			g.justify(label, 2)
		case "right":
			g.align(label, 1)
			g.justify(label, 1)
		}
		g.markup(label, markup)
		i = j
	}
}

func (g *gtkUI) imageWidget(data []byte, size int32) uintptr {
	if len(data) == 0 || len(data) > 1<<20 {
		return 0
	}
	b := g.bytes(unsafe.Pointer(&data[0]), uintptr(len(data)))
	runtime.KeepAlive(data)
	texture := g.texture(b, 0)
	g.freeBytes(b)
	if texture == 0 {
		return 0
	}
	defer g.unref(texture)
	if size == 0 {
		pic := g.picture(texture)
		g.style(pic, "preview")
		return pic
	}
	pic := g.iconPicture(texture)
	g.iconSize(pic, size)
	return pic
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
func (g *gtkUI) menuSymbol(box uintptr, r item) {
	if symbol, ok := menuSymbols[r.id]; ok {
		mark := g.powerIcon(symbol.gtk + "-symbolic")
		g.valign(mark, 3)
		if r.kind == "nav" {
			g.iconSize(mark, 19)
		} else {
			g.iconSize(mark, 17)
			g.style(mark, "menuMark")
			g.style(mark, symbol.tone)
		}
		g.append(box, mark)
	}
}

func (g *gtkUI) menuLabel(r item) uintptr {
	box := g.newBox(0, 10)
	g.menuSymbol(box, r)
	if strings.HasPrefix(r.id, "guide:") {
		mark := g.powerIcon("text-x-generic-symbolic")
		g.style(mark, "guideMark")
		g.valign(mark, 3)
		g.append(box, mark)
	}
	if r.hasCaption() {
		col := g.newBox(1, 4)
		g.horizontal(col, 1)
		g.valign(col, 3)
		title := g.label(col, r.text, "serviceTitle")
		if r.detail == "unread" {
			g.markup(title, "<span foreground=\""+fcAttention+"\">●</span> "+html.EscapeString(r.noticeLabel()))
		}
		if r.value != "" {
			g.label(col, r.menuCaption(), "value")
		}
		g.append(box, col)
		g.label(box, r.menuIndicator(), "arrow")
		return box
	}
	title := g.newLabel(r.text)
	g.horizontal(title, 1)
	g.ellipsize(title, 3)
	g.align(title, 0)
	g.append(box, title)
	if r.toggle != nil {
		// Let the containing button make a single, validated settings change.
		toggle := g.newSwitch()
		if *r.toggle {
			g.setSwitch(toggle, 1)
		}
		g.valign(toggle, 3)
		g.canTarget(toggle, 0)
		g.focusable(toggle, 0)
		g.append(box, toggle)
		return box
	}
	if r.value != "" {
		value := g.newLabel(r.value)
		g.style(value, "value")
		g.ellipsize(value, 3)
		g.align(value, 1)
		g.append(box, value)
	}
	arrow := g.newLabel(r.menuIndicator())
	g.style(arrow, "arrow")
	g.append(box, arrow)
	return box
}

func (g *gtkUI) serviceSummary(parent uintptr, s *serviceSummary) {
	row := g.newBox(0, 12)
	left := g.newBox(1, 4)
	g.horizontal(left, 1)
	g.valign(left, 3)
	g.label(left, s.title, "serviceTitle")
	if s.subtitle != "" {
		g.label(left, s.subtitle, "note")
	}
	g.append(row, left)
	if s.status != "" || s.value != "" {
		right := g.newBox(1, 5)
		g.valign(right, 3)
		if s.status != "" {
			tag := g.newLabel(s.status)
			g.style(tag, "serviceTag")
			g.style(tag, s.tone)
			g.halign(tag, 2)
			g.append(right, tag)
		}
		if s.value != "" {
			value := g.newLabel(s.value)
			g.style(value, "serviceValue")
			g.align(value, 1)
			g.append(right, value)
		}
		g.append(row, right)
	}
	g.append(parent, row)
}

func (g *gtkUI) choiceMark(selected bool) uintptr {
	mark := g.newBox(0, 0)
	g.style(mark, "choiceMark")
	// Do not inherit the tick's expansion into the row.
	g.horizontal(mark, 0)
	g.halign(mark, 3)
	g.valign(mark, 3)
	if selected {
		g.style(mark, "chosen")
		tick := g.powerIcon("object-select-symbolic")
		g.iconSize(tick, 16)
		g.horizontal(tick, 1)
		g.append(mark, tick)
	}
	return mark
}

func (g *gtkUI) routeLabel(r item) uintptr {
	box := g.newBox(0, 10)
	if r.routeChoice() {
		g.append(box, g.choiceMark(r.routeSelected))
	}
	label := g.newLabel(r.text)
	g.align(label, 0)
	if r.routeCount != "" {
		g.ellipsize(label, 3)
		g.halign(label, 1)
		g.append(box, label)
		count := g.newLabel(r.routeCount)
		g.style(count, "periodDiscount")
		g.valign(count, 3)
		g.append(box, count)
	} else {
		g.wrap(label, 1)
		g.horizontal(label, 1)
		g.append(box, label)
	}
	return box
}

func (g *gtkUI) periodButton(r item) uintptr {
	v := r.period
	button := g.newToggle(r.text)
	box := g.newBox(0, 12)
	g.style(button, "periodRow")
	if v.selected {
		g.setActiveToggle(button, 1)
	}
	g.append(box, g.choiceMark(v.selected))
	left, right := g.newBox(1, 4), g.newBox(1, 4)
	g.horizontal(left, 1)
	name := g.newBox(0, 6)
	// Fixed billing-cycle names are single-line. A wrapping label next to
	// the discount pill reports inconsistent height-for-width on GTK 4.
	period := g.newLabel(v.name)
	g.style(period, "price")
	g.ellipsize(period, 3)
	g.tip(period, v.name)
	g.append(name, period)
	if v.discount != "" {
		discount := g.newLabel(v.discount)
		g.style(discount, "periodDiscount")
		g.valign(discount, 3)
		g.append(name, discount)
	}
	g.append(left, name)
	caption := g.label(left, v.caption, "secondary")
	if v.original {
		g.markup(caption, "<s>"+html.EscapeString(v.caption)+"</s>")
	}
	total := g.newLabel(v.total)
	g.style(total, "price")
	g.align(total, 1)
	g.append(right, total)
	g.valign(right, 3)
	g.append(box, left)
	g.append(box, right)
	g.buttonChild(button, box)
	return button
}

func (g *gtkUI) showDelay(w uintptr, text string) {
	g.buttonText(w, text)
	if g.removeStyle != nil {
		for _, tone := range []string{"good", "slow", "failed"} {
			g.removeStyle(w, tone)
		}
	}
	if tone := delayTone(text); tone != "" {
		g.style(w, tone)
	}
}

func (g *gtkUI) button(parent uintptr, r item, selected bool) {
	var w uintptr
	if r.period != nil {
		w = g.periodButton(r)
	} else {
		w = g.newButton(r.text)
	}
	if r.disabled {
		g.enable(w, 0)
	}
	if r.record != nil {
		g.buttonChild(w, g.recordWidget(*r.record))
		g.style(w, "recordControl")
		g.tip(w, r.text)
		g.signal(w, "clicked", g.click, 0, 0, 0)
		g.id[w] = r.id
		g.append(parent, w)
		return
	}
	if r.menuRow {
		g.style(w, "menuRow")
		if r.id == "lines" {
			g.style(w, "node")
			g.buttonChild(w, g.homeRoute(r))
		} else {
			g.buttonChild(w, g.menuLabel(r))
		}
		g.tip(w, strings.TrimSpace(r.text+"   "+r.value))
	}
	if r.badged() {
		box := g.newBox(0, 8)
		title := g.newLabel(r.text)
		if r.kind == "nav" {
			g.menuSymbol(box, r)
			g.horizontal(title, 1)
			g.align(title, 0)
		}
		g.append(box, title)
		bubble := g.newLabel("")
		g.style(bubble, "unread")
		if r.kind == "nav" {
			g.style(bubble, "rootUnread")
		}
		g.valign(bubble, 3)
		g.append(box, bubble)
		g.bubbles[w] = bubble
		g.setBubble(bubble, g.badges.count(r.id))
		g.buttonChild(w, box)
	}
	if r.detail == "tab-first" || r.detail == "tab-middle" || r.detail == "tab-last" || r.detail == "pair-left" || r.detail == "pair-right" {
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
		g.requestSize(w, homePowerSize-40, homePowerSize-40)
		g.tip(w, r.text)
		content := g.newBox(1, 7)
		g.valign(content, 3)
		icon := g.powerIcon("system-shutdown-symbolic")
		g.iconSize(icon, 42)
		g.append(content, icon)
		if r.id == "connect" {
			g.home.power = icon
			g.home.spinner = g.newSpinner()
			g.requestSize(g.home.spinner, 42, 42)
			g.halign(g.home.spinner, 3)
			g.append(content, g.home.spinner)
			g.visible(g.home.spinner, 0)
		}
		caption := r.powerCaption(time.Now())
		if caption != "" {
			text := g.newLabel(caption)
			if r.id == "connect" {
				g.home.caption = text
			}
			g.append(content, text)
			if !r.started.IsZero() {
				g.style(w, "live")
				g.clockLabel, g.clockRow = text, r
				g.clockRow.text = caption
			}
		}
		g.buttonChild(w, content)
	}
	if !r.powerButton() {
		g.requestSize(w, -1, int32(r.minHeight()))
	}
	if r.capsule() {
		g.style(w, "capsule")
		if r.destructive() {
			g.style(w, "dangerAction")
		}
		if r.id != "latency" {
			label := g.newLabel(r.text)
			if r.id == "checkout" {
				g.clockLabel, g.clockRow = label, r
			}
			if r.detail == "unread" {
				g.markup(label, `<span foreground="`+fcAttention+`">●</span> `+html.EscapeString(r.noticeLabel()))
			}
			g.wrap(label, 1)
			g.justify(label, 2)
			g.buttonChild(w, label)
		}
	}
	if r.id == "chat-photo" {
		icon := g.powerIcon("insert-image-symbolic")
		g.iconSize(icon, 22)
		g.buttonChild(w, icon)
		g.tip(w, r.text)
		g.requestSize(w, 44, 44)
	}
	if r.routeRow() {
		g.buttonChild(w, g.routeLabel(r))
		g.tip(w, r.routeLabel())
		g.style(w, "routeRow")
		if r.routeSelected {
			g.style(w, "selected")
		}
	}
	if r.id == "latency" {
		g.retry = w
	} else if r.hasDelay() {
		// Sibling buttons keep a latency click out of the route action.
		row := g.newBox(0, 8)
		g.append(parent, row)
		g.horizontal(w, 1)
		g.style(w, "button")
		g.signal(w, "clicked", g.click, 0, 0, 0)
		g.id[w] = r.id
		g.append(row, w)
		delay := g.newButton(r.detail)
		g.style(delay, "delay")
		g.showDelay(delay, r.detail)
		g.style(delay, "flat")
		g.tip(delay, tr("重新检测")+" · "+r.routeLabel())
		g.delayLabels[r.id] = delay
		g.id[delay] = "latency:" + r.id
		g.signal(delay, "clicked", g.click, 0, 0, 0)
		g.append(row, delay)
		if action := r.foldAction(); action != "" {
			disclosure := g.newButton(r.foldLabel())
			g.style(disclosure, "flat")
			g.style(disclosure, "routeRow")
			g.requestSize(disclosure, fcHeightIcon, fcHeightIcon)
			g.buttonChild(disclosure, g.powerIcon(yn(r.routeOpen, "pan-up-symbolic", "pan-down-symbolic")))
			g.tip(disclosure, r.foldLabel())
			g.signal(disclosure, "clicked", g.click, 0, 0, 0)
			g.id[disclosure] = action
			g.append(row, disclosure)
		} else {
			// Reserve the same trailing column on individual nodes.
			spacer := g.newBox(0, 0)
			g.requestSize(spacer, routeDisclosureColumn-8, -1)
			g.append(row, spacer)
		}
		return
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
	if r.kind == "nav" {
		g.id[w] = "@tab:" + r.id
	}
	g.append(parent, w)
}
func (g *gtkUI) showFeedback(text string) {
	if g.feedbackLabel == 0 {
		return
	}
	g.text(g.feedbackLabel, text)
	if text == "" {
		g.visible(g.feedbackLabel, 0)
	} else {
		g.visible(g.feedbackLabel, 1)
	}
}

func (g *gtkUI) copyText(value string) bool {
	c := g.clipboard(g.screen())
	if c == 0 {
		return false
	}
	g.writeText(c, value)
	return true
}

// Reuse the GTK viewport and its adjustment for an update within the
// same list. Dropping the scrolled window also drops native kinetic scroll.
func (g *gtkUI) pageContent(p page) (uintptr, uintptr) {
	if p.preserveScroll {
		if g.recordFooter != 0 {
			g.remove(g.column, g.recordFooter)
			g.recordFooter = 0
		}
		for widget, id := range g.id {
			if !strings.HasPrefix(id, "@tab:") {
				delete(g.id, widget)
				delete(g.bubbles, widget)
			}
		}
		for child := g.firstChild(g.content); child != 0; child = g.firstChild(g.content) {
			g.remove(g.content, child)
		}
		return g.content, g.plans.scroll
	}
	g.recordFooter = 0
	g.bubbles = map[uintptr]uintptr{}
	g.id = map[uintptr]string{}
	g.root = g.newBox(0, 0)
	if len(p.tabs) > 0 {
		nav := g.newBox(1, 8)
		// Keep the button labels expandable inside the sidebar only.
		g.horizontal(nav, 0)
		g.style(nav, "rail")
		for _, r := range p.tabs {
			g.button(nav, r, r.id == p.tab())
		}
		g.append(g.root, nav)
	}
	col := g.newBox(1, 4)
	g.column = col
	g.horizontal(col, 1)
	g.vertical(col, 1)
	// Keep feedback outside the scrolled content, over the detail pane only.
	overlay := g.newOverlay()
	g.horizontal(overlay, 1)
	g.vertical(overlay, 1)
	g.overlayContent(overlay, col)
	g.append(g.root, overlay)
	g.feedbackLabel = g.newLabel("")
	g.style(g.feedbackLabel, "feedback")
	g.halign(g.feedbackLabel, 3)
	g.valign(g.feedbackLabel, 2)
	g.canTarget(g.feedbackLabel, 0)
	g.bottomMargin(g.feedbackLabel, 26)
	g.addOverlay(overlay, g.feedbackLabel)
	g.visible(g.feedbackLabel, 0)
	if g.w != nil && g.w.feedback.text != "" {
		g.showFeedback(g.w.feedback.text)
	}
	if p.homePage() {
		g.homeHeader(col, p)
	}
	g.notice = g.label(col, p.notice, "status")
	if p.records && p.notice == "" {
		g.visible(g.notice, 0)
	}
	if p.homePage() && p.notice == "" {
		g.visible(g.notice, 0)
	}
	scroll := g.newScroll()
	if p.nextRecords != "" {
		g.signal(g.adjustment(scroll), "value-changed", g.recordsScroll, 0, 0, 0)
	}
	if p.root {
		g.signal(g.adjustment(scroll), "value-changed", g.scrollChanged, 0, 0, 0)
	}
	g.chatScroll = 0
	if p.chat.Thread != "" {
		g.chatScroll = scroll
	}
	g.horizontal(scroll, 1)
	g.vertical(scroll, 1)
	g.append(col, scroll)
	body := g.newBox(1, fcActionGap)
	g.content = body
	g.style(body, "workspace")
	if p.records {
		g.recordDark = g.recordColors()
		g.style(body, "recordPage")
		g.style(body, yn(g.recordDark, "night", "day"))
	}
	return body, scroll
}

func (g *gtkUI) display(p page) {
	if p.keep && p.slide != nil {
		g.updateBulletin(p.slide)
		return
	}
	g.title(g.win, tr("快猫"))
	if !p.keep && p.delays == nil && g.theme != p.theme {
		g.theme = p.theme
		css := ""
		if g.theme != "" {
			bg, fg, card, muted := "#f4f6fb", "#16223a", "#ffffff", "#566982"
			if g.theme == "dark" {
				bg, fg, card, muted = "#10141d", "#edf2ff", "#1c2433", "#bbcae3"
			}
			css = fmt.Sprintf("window, .workspace { background-color:%s; color:%s; } button, entry, entry text { background-image:none; background-color:%s; color:%s; } .note, .status {color:%s;} .primary {background-color:%s;color:white;} button:hover {background-color:%s;color:white;}", bg, fg, card, fg, muted, fcBrand, fcBrand)
			if g.theme == "dark" {
				css += " .button.capsule {color:#c8daff;} button.capsule.dangerAction {color:#ffa8ac;}"
			} else {
				css += " .button.capsule {color:#304e8e;} button.capsule.dangerAction {color:#ab1933;}"
			}
		}
		if g.theme != "" {
			if g.theme == "dark" {
				css += `
 .homeInfo,.workspace .serviceCard,.workspace .planCard,.workspace .menuRow.node,.homeModes .mode:checked {background-color:#1c2433;color:#edf2ff;}
 .primary.power {background:#38455c;color:#ffffff;}
 .primary.power.live {background:#4566ae;}
 .homeInfo .pill:not(.active) {background:rgba(255,255,255,0.24);}
 .homeModes {background-color:rgba(255,255,255,0.09);}
 .homeModes .mode:checked {background-color:#3b4659;}
 .nodeName,.globe,.noticeIcon {color:#afc8ff;}
 .connection.valid {color:#61dba9;}
 .homeModes .mode {color:#bbcae3;}
`
			} else {
				css += `
 .homeInfo,.workspace .serviceCard,.workspace .planCard,.workspace .menuRow.node,.homeModes .mode:checked {background-color:white;color:#16223a;}
 .homeModes .mode {color:#566982;}
 .primary.power {background:#e1e8f5;color:#3d4f6e;}
 .primary.power.live {background:#4566ae;color:white;}
`
			}
			css += `
 .rail button {background:none;}
 .rail button:hover {background-color:rgba(69,102,174,0.16);color:inherit;}
 .rail button.suggested-action {background-color:#4566ae;color:white;}
 .homeInfo .bulletin,.homeInfo .dot {color:inherit;background:none;}
 .homeModes .mode:not(:checked) {background:transparent;}
 .workspace .menuRow.node:hover {color:inherit;}
`
			css += `
 .workspace button.button.capsule {background-color:rgba(69,102,174,0.13);}
 .workspace button.button.capsule:hover {background-color:rgba(69,102,174,0.22);color:inherit;}
 .workspace button.capsule.dangerAction{background-color:rgba(215,57,77,0.14);}
 .workspace .serviceCard button.menuRow, .workspace .serviceCard button.routeRow,.workspace .serviceCard button.delay,.workspace .serviceCard button.periodRow {background:none;color:inherit;}
 .workspace .serviceCard button.menuRow:hover,.workspace .serviceCard button.routeRow:hover,.workspace .serviceCard button.delay:hover,.workspace .serviceCard button.periodRow:hover {background-color:rgba(69,102,174,0.15);}
 .workspace .periodRow:checked {background-color:rgba(69,102,174,0.085);}
`
			if g.theme == "dark" {
				css += `
 .workspace .serviceCard button.delay.good {color:#61dba9;}
 .workspace .serviceCard button.delay.slow {color:#ffc15a;}
 .workspace .serviceCard button.delay.failed {color:#ffacad;}
 .workspace .planCost {color:#afc8ff;}
 .serviceCard entry,.serviceCard entry text {background-color:#121a28;color:#edf2ff;}
`
			} else {
				css += `
 .workspace .serviceCard button.delay.good {color:#16744f;}
 .workspace .serviceCard button.delay.slow {color:#974703;}
 .workspace .serviceCard button.delay.failed {color:#a83542;}
 .workspace .planCost {color:#4566ae;}
 .serviceCard entry,.serviceCard entry text {background-color:#f4f6fb;color:#16223a;}
`
			}
		}
		g.css(g.palette, css, -1)
	}
	if p.delays != nil {
		for id, label := range p.delays {
			if field := g.delayLabels[id]; field != 0 {
				g.showDelay(field, label)
				g.enable(field, map[bool]int32{true: 0, false: 1}[p.measuring])
			}
		}
		if g.retry != 0 {
			g.buttonText(g.retry, retryText(p.measuring))
			g.enable(g.retry, map[bool]int32{true: 0, false: 1}[p.measuring])
		}
		return
	}
	if g.badges.count("home") != p.badges.count("home") {
		g.updateLauncher(p.badges.count("home"))
	}
	if p.keep || p.preserveScroll {
		if g.badges != p.badges {
			for w, label := range g.bubbles {
				g.setBubble(label, p.badges.count(strings.TrimPrefix(g.id[w], "@tab:")))
			}
			g.badges = p.badges
		}
		g.text(g.notice, p.notice)
		if g.home.header != 0 || (g.w != nil && g.w.current.records) {
			if p.notice == "" {
				g.visible(g.notice, 0)
			} else {
				g.visible(g.notice, 1)
			}
		}
		if p.keep {
			return
		}
	}
	draft := map[string]string{}
	var active string
	var start, end int32
	if p.relabel {
		focus := g.focusedWidget(g.win)
		for key, field := range g.fields {
			draft[key] = g.readField(key, field)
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
	g.fields = map[string]uintptr{}
	g.checks = map[string]uintptr{}
	g.delayLabels = map[string]uintptr{}
	g.retry = 0
	g.home = homeWidgets{}
	if g.content == 0 {
		p.preserveScroll = false
	}
	body, scroll := g.pageContent(p)
	g.clockLabel = 0
	workspace := body
	if p.homePage() {
		g.style(body, "homeBody")
		workspace = g.newBox(1, 0)
		g.home.panel = workspace
		g.vertical(workspace, 1)
		g.append(body, workspace)
	} else {
		header := g.newBox(0, 12)
		g.horizontal(g.label(header, p.title, "hero"), 1)
		if p.shortcut.id != "" {
			g.button(header, p.shortcut, false)
		}
		if p.support.id != "" {
			g.button(header, p.support, false)
		}
		g.append(body, header)
	}
	g.plans = gtkPlanShelf{scroll: scroll}
	if p.section == "login" || p.section == "register" {
		g.plans.auth = workspace
	}
	p.rows = p.displayRows()
	var info, serviceBox uintptr
	for i, r := range p.rows {
		body := workspace
		if r.serviceCard > 0 {
			if i == 0 || p.rows[i-1].serviceCard != r.serviceCard {
				compact := r.menuRow || r.routeRow() || r.period != nil || p.section == "lines"
				spacing := int32(10)
				if compact {
					spacing = 0
				}
				if p.records {
					spacing = int32(r.cardGap)
				}
				serviceBox = g.newBox(1, spacing)
				if p.records {
					g.style(serviceBox, fmt.Sprintf("inset-%d", r.cardPad))
				}
				g.style(serviceBox, "serviceCard")
				if compact {
					g.style(serviceBox, "menuGroup")
				}
				g.append(body, serviceBox)
			}
			body = serviceBox
		}
		if r.record != nil {
			g.appendRecord(body, p.rows, i)
			continue
		}
		if r.summary != nil {
			g.serviceSummary(body, r.summary)
			continue
		}
		if r.planCard > 0 {
			body = g.planContainer(workspace, r.planCard)
		}
		if r.homeCard {
			if info == 0 {
				card := g.newBox(1, 0)
				g.style(card, "homeInfo")
				g.requestSize(card, -1, homeInfoHeight)
				g.vertical(card, 0)
				g.append(body, card)
				info = g.newBox(1, 5)
				g.vertical(info, 1)
				g.append(card, info)
				if p.slide != nil {
					g.homeBulletin(info, p.slide)
				} else {
					g.valign(info, 3)
				}
				g.homeSpace(body)
			}
			if p.slide != nil {
				continue
			}
			body = info
		} else if p.homePage() && !r.powerButton() && r.detail != "connection-status" && r.detail != "connection-online" &&
			r.id != "lines" && !strings.HasPrefix(r.id, "routing-mode:") {
			spacer := g.newBox(1, 0)
			g.requestSize(spacer, -1, 8)
			g.append(body, spacer)
		}
		if r.id == "tool:applyDNS" || (r.id == "checkout" && p.section == "checkout") {
			footer := g.newBox(1, 0)
			g.style(footer, "checkoutAction")
			g.recordFooter = footer
			g.button(footer, r, false)
			g.append(g.column, footer)
			continue
		}
		if (r.detail == "tab-first" && i+2 < len(p.rows)) || (r.kind == "metric" && r.detail == "pair-left" && i+1 < len(p.rows)) {
			count := 3
			if r.detail == "pair-left" {
				count = 2
			}
			group := g.newBox(0, 8)
			g.homogeneous(group, 1)
			for _, col := range p.rows[i : i+count] {
				if col.kind == "metric" {
					tile := g.newBox(1, 5)
					g.style(tile, "metric")
					g.requestSize(tile, -1, int32(col.minHeight()))
					g.align(g.label(tile, col.text, "note"), 0.5)
					g.align(g.label(tile, col.value, "metricValue"), 0.5)
					g.append(group, tile)
				} else {
					g.button(group, col, false)
				}
			}
			g.append(body, group)
			continue
		}
		if r.detail == "tab-middle" || r.detail == "tab-last" {
			continue
		}
		if r.detail == "pair-left" || r.detail == "pair-right" || r.detail == "banner-title" || r.detail == "banner-close" {
			if (r.detail == "pair-left" || r.detail == "banner-title") && i+1 < len(p.rows) {
				if r.id == "routing-mode:rule" {
					pair := g.newBox(0, 0)
					g.style(pair, "homeModes")
					g.requestSize(pair, homeSegmentWidth, 40)
					g.halign(pair, 3)
					g.homogeneous(pair, 1)
					var first uintptr
					for _, mode := range p.rows[i : i+2] {
						w := g.newToggle(mode.text)
						g.requestSize(w, -1, int32(mode.minHeight()))
						if first == 0 {
							first = w
						} else {
							g.toggleGroup(w, first)
						}
						g.style(w, "mode")
						if mode.kind == "primary" {
							g.setActiveToggle(w, 1)
						}
						g.horizontal(w, 1)
						g.id[w] = mode.id
						g.signal(w, "clicked", g.click, 0, 0, 0)
						g.append(pair, w)
					}
					g.append(body, pair)
					g.homeSpace(body)
					continue
				}
				pair := g.newBox(0, fcActionGap)
				if r.detail == "pair-left" {
					g.homogeneous(pair, 1)
				}
				g.button(pair, r, false)
				g.button(pair, p.rows[i+1], false)
				g.append(body, pair)
			}
			continue
		}
		if r.id == "chat-photo" {
			continue
		} // rendered beside the native entry
		if r.chatBubble() && p.section == "support" {
			g.chatMessage(body, r)
			continue
		}
		if r.id == "recover" && i > 0 && p.rows[i-1].id == "register" {
			continue
		}
		if r.id == "register" && i+1 < len(p.rows) && p.rows[i+1].id == "recover" {
			pair := g.newBox(0, fcActionGap)
			g.homogeneous(pair, 1)
			g.button(pair, r, false)
			g.button(pair, p.rows[i+1], false)
			g.append(body, pair)
			continue
		}
		switch r.kind {
		case "button", "primary":
			g.button(body, r, false)
			if r.id == "lines" && p.homePage() {
				g.homeSpace(body)
			}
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
		case "checkbox":
			w := g.newCheck(r.text)
			g.checks[r.id] = w
			if r.detail == "on" {
				g.setCheck(w, 1)
			}
			if r.id == "remember" {
				g.signal(w, "toggled", g.forgot, 0, 0, 0)
			}
			g.append(body, w)
		case "password", "entry":
			if r.id == "addresses" {
				field := g.textView()
				g.textWrap(field, 3)
				g.style(field, "form")
				g.tip(field, r.text)
				g.writeField(r.id, field, r.detail)
				g.fields[r.id] = field
				g.append(body, field)
				continue
			}
			if !p.records {
				g.label(body, r.text, "note")
			}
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
			if r.disabled {
				g.enable(field, 0)
			}
			if p.section == "support" && r.id == "text" {
				g.style(field, "messageInput")
				if i > 0 && p.rows[i-1].id == "chat-photo" {
					row := g.newBox(0, 8)
					g.button(row, p.rows[i-1], false)
					g.horizontal(field, 1)
					g.append(body, row)
					body = row
				}
				if g.emojiIcon != nil {
					g.emojiIcon(field, 1)
				}
			}
			g.tip(field, r.text)
			if r.id == "email" && p.loginEmail != "" {
				g.set(field, p.loginEmail)
			}
			if r.id == "password" && p.loginPassword != "" {
				g.set(field, p.loginPassword)
			}
			if p.relabel {
				g.set(field, draft[r.id])
			}
			g.fields[r.id] = field
			g.append(body, field)
		case "image":
			size := map[string]int32{"speaker": 30, "brand": 76, "avatar": 52}[r.detail]
			if pic := g.imageWidget(r.image, size); pic != 0 {
				if r.detail == "speaker" {
					g.halign(pic, 1)
				}
				g.append(body, pic)
			}
		case "planText":
			g.planDescription(body, r)
		default:
			w := g.label(body, r.text, r.kind)
			if r.detail == "plan-cost" {
				g.style(w, "planCost")
			}
			if r.detail == "connection-status" || r.detail == "connection-online" {
				g.align(w, 0.5)
				g.style(w, "connection")
				g.homeSpace(body)
				if r.detail == "connection-online" {
					g.style(w, "valid")
				}
			}
			if p.section == "support" && (r.kind == "label" || r.kind == "note") {
				if r.detail == "outgoing" {
					g.align(w, 1)
				} else if r.detail == "notice" {
					g.align(w, 0.5)
				}
			}
		}
	}
	if p.measuring {
		if g.retry != 0 {
			g.enable(g.retry, 0)
		}
		for _, delay := range g.delayLabels {
			g.enable(delay, 0)
		}
	}
	if p.preserveScroll {
		g.layoutPlans()
		return
	}
	g.scroll(scroll, body)
	// Let the old editable finish its focus-out before detaching the page.
	if g.focusedWidget(g.win) != 0 {
		g.setWindowFocus(g.win, 0)
	}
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
		if w := g.fields[p.focus]; w != 0 {
			g.grabFocus(w)
		}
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
	if h := g.home.header; h != 0 {
		if on {
			g.enable(h, 0)
		} else {
			g.enable(h, 1)
			g.stopConnection()
		}
	}
	if on {
		if focused := g.focusedWidget(g.win); focused != 0 && g.hasParent(focused, g.content) != 0 {
			g.setWindowFocus(g.win, 0)
		}
		g.enable(g.content, 0)
		if g.recordFooter != 0 {
			g.enable(g.recordFooter, 0)
		}
		if g.home.header == 0 {
			g.text(g.notice, tr("正在处理…"))
		}
	} else {
		g.enable(g.content, 1)
		if g.recordFooter != 0 {
			g.enable(g.recordFooter, 1)
		}
		g.text(g.notice, "")
		if g.home.header != 0 {
			g.visible(g.notice, 0)
		}
	}
}
func (g *gtkUI) activate(action string, values map[string]string) bool {
	for k, v := range values {
		if k == "agree" && v == "yes" && g.checks[k] != 0 {
			g.setCheck(g.checks[k], 1)
			continue
		}
		w := g.fields[k]
		if w == 0 {
			return false
		}
		g.writeField(k, w, v)
	}
	for w, id := range g.id {
		if id == action || id == "@tab:"+action {
			// This is the lab's pointer click. Keyboard activation delays the
			// clicked signal until after the animation and can miss a redraw.
			if g.isSensitive(w) == 0 {
				return false
			}
			g.emitClicked(w, "clicked")
			return true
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
	g.setWindowIcon()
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
			now := time.Now()
			if g.clockRow.id == "checkout" {
				if g.clockRow.quoteExpired(now) {
					g.text(g.clockLabel, tr("刷新报价"))
					g.clockLabel = 0
				}
			} else if label := g.clockRow.powerCaption(now); label != g.clockRow.text {
				g.clockRow.text = label
				g.text(g.clockLabel, label)
			}
		}
		g.w.focus(g.isActive(g.win) != 0)
		for n := 0; n < 64 && g.iteration(0, 0) != 0; n++ {
		}
		g.layoutPlans()
		g.iteration(0, 1)
	}
	g.dropNotice()
	g.closeLauncher()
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
