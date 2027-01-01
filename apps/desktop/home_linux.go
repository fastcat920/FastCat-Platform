//go:build linux && !android

package main

import (
	"strconv"
	"strings"

	"fastcat.local/platform/design/brand"
	"github.com/ebitengine/purego"
)

// Handles in homeWidgets are borrowed from the current GTK tree.
type homeWidgets struct {
	header, popover, spinner, power, caption, panel uintptr
	stack                                           uintptr
	pages                                           [2]gtkBulletin
	dots                                            []uintptr
	current, slot                                   int
}

type gtkBulletin struct {
	root, title, date, body, icon, article, headline, unread uintptr
}
type gtkHome struct {
	home                                                    homeWidgets
	toggleTransport                                         uintptr
	newMenu, newPopover, newSwitch, newSpinner, newStack    func() uintptr
	menuIcon, removeStyle                                   func(uintptr, string)
	menuPopover, popoverContent, stackPage                  func(uintptr, uintptr)
	stackAdd                                                func(uintptr, uintptr) uintptr
	transition, resizable, setSwitch, maxLines, setSpinning func(uintptr, int32)
	duration                                                func(uintptr, uint32)
	popdown                                                 func(uintptr)
	monitors                                                func(uintptr) uintptr
	monitorAt                                               func(uintptr, uint32) uintptr
	geometry                                                func(uintptr, *[4]int32)
}

func (g *gtkUI) bindHome(lib uintptr) {
	for k, f := range map[string]any{
		"gtk_window_set_resizable": &g.resizable,
		"gtk_menu_button_new":      &g.newMenu, "gtk_menu_button_set_icon_name": &g.menuIcon, "gtk_menu_button_set_popover": &g.menuPopover,
		"gtk_popover_new": &g.newPopover, "gtk_popover_set_child": &g.popoverContent, "gtk_popover_popdown": &g.popdown,
		"gtk_switch_new": &g.newSwitch, "gtk_switch_set_active": &g.setSwitch,
		"gtk_spinner_new": &g.newSpinner, "gtk_spinner_set_spinning": &g.setSpinning, "gtk_label_set_lines": &g.maxLines,
		"gtk_stack_new": &g.newStack, "gtk_stack_add_child": &g.stackAdd, "gtk_stack_set_visible_child": &g.stackPage,
		"gtk_stack_set_transition_type": &g.transition, "gtk_stack_set_transition_duration": &g.duration,
		"gtk_widget_remove_css_class": &g.removeStyle,
		"gdk_display_get_monitors":    &g.monitors, "g_list_model_get_item": &g.monitorAt, "gdk_monitor_get_geometry": &g.geometry,
	} {
		purego.RegisterLibFunc(f, lib, k)
	}
	g.toggleTransport = purego.NewCallback(func(control uintptr, _ int32, _ uintptr) int32 {
		if id, ok := g.id[control]; ok && g.w != nil {
			g.popdown(g.home.popover)
			g.w.send(id, nil)
		}
		// Persist via the SDK before the switch can change.
		return 1
	})
}

func (g *gtkUI) fixWindow() {
	width, height := int32(desktopWidth), int32(desktopHeight)
	if monitor := g.monitorAt(g.monitors(g.screen()), 0); monitor != 0 {
		var area [4]int32
		g.geometry(monitor, &area)
		g.unref(monitor)
		if area[2] > 0 && area[3] > 64 {
			width = min(width, area[2])
			height = min(height, area[3]-64)
		}
	}
	g.size(g.win, width, height)
	g.resizable(g.win, 0)
}

func (g *gtkUI) homeHeader(parent uintptr, p page) {
	h := g.newBox(0, 10)
	g.home.header = h
	g.style(h, "homeHeader")
	if logo := g.imageWidget(brand.Logo, 36); logo != 0 {
		g.append(h, logo)
	}
	g.horizontal(g.label(h, tr("快猫"), "wordmark"), 1)
	for _, r := range []item{p.shortcut, p.support} {
		if r.id == "" {
			continue
		}
		button := g.newButton(r.text)
		g.style(button, "homeTool")
		g.requestSize(button, fcHeightIcon, fcHeightIcon)
		g.tip(button, r.text)
		icon := g.powerIcon(yn(r.id == "inbox", "preferences-system-notifications-symbolic", "audio-headphones-symbolic"))
		g.iconSize(icon, 19)
		overlay := g.newOverlay()
		g.overlayContent(overlay, icon)
		bubble := g.newLabel("")
		g.halign(bubble, 2)
		g.valign(bubble, 1)
		g.style(bubble, "unread")
		g.addOverlay(overlay, bubble)
		g.bubbles[button] = bubble
		g.setBubble(bubble, p.badges.count(r.id))
		g.id[button] = r.id
		g.signal(button, "clicked", g.click, 0, 0, 0)
		g.buttonChild(button, overlay)
		g.append(h, button)
	}
	if len(p.more) > 0 {
		menu := g.newMenu()
		g.menuIcon(menu, "view-more-symbolic")
		g.requestSize(menu, fcHeightIcon, fcHeightIcon)
		g.style(menu, "homeTool")
		g.tip(menu, tr("更多"))
		pop := g.newPopover()
		g.home.popover = pop
		list := g.newBox(1, 9)
		g.style(list, "homeOptions")
		for _, option := range p.more {
			if option.id == "full-tunnel" || option.id == "adapter" {
				row := g.newBox(0, 16)
				g.horizontal(g.label(row, option.title, ""), 1)
				toggle := g.newSwitch()
				g.valign(toggle, 3)
				g.tip(toggle, option.title)
				if option.checked {
					g.setSwitch(toggle, 1)
				}
				if option.locked {
					g.enable(row, 0)
				}
				g.tip(row, option.hint)
				g.id[toggle] = option.id
				g.signal(toggle, "state-set", g.toggleTransport, 0, 0, 0)
				g.append(row, toggle)
				g.append(list, row)
			} else {
				action := g.newButton(option.title)
				g.style(action, "flat")
				g.id[action] = option.id
				g.signal(action, "clicked", g.click, 0, 0, 0)
				g.append(list, action)
			}
		}
		g.popoverContent(pop, list)
		g.menuPopover(menu, pop)
		g.append(h, menu)
	}
	g.append(parent, h)
}

func (g *gtkUI) homeRoute(r item) uintptr {
	row := g.newBox(0, 12)
	icon := g.powerIcon("network-workgroup-symbolic")
	g.iconSize(icon, 18)
	g.style(icon, "globe")
	g.valign(icon, 3)
	g.append(row, icon)
	group := g.newBox(1, 2)
	g.horizontal(group, 1)
	g.valign(group, 3)
	g.label(group, r.text, "nodeTitle")
	name := g.label(group, r.value, "nodeName")
	g.ellipsize(name, 3)
	g.maxLines(name, 2)
	g.append(row, group)
	if r.detail != "" {
		g.valign(g.label(row, r.detail, "homeDelay"), 3)
	}
	g.label(row, r.menuIndicator(), "arrow")
	return row
}

func (g *gtkUI) startConnection() {
	h := &g.home
	if h.power == 0 {
		return
	}
	g.visible(h.power, 0)
	g.visible(h.spinner, 1)
	g.setSpinning(h.spinner, 1)
	g.text(h.caption, tr("连接中···"))
	g.text(g.notice, "")
}
func (g *gtkUI) stopConnection() {
	h := &g.home
	if h.power == 0 {
		return
	}
	g.visible(h.power, 1)
	g.visible(h.spinner, 0)
	g.setSpinning(h.spinner, 0)
	g.text(h.caption, homeConnectCaption())
}

func (g *gtkUI) homeSpace(parent uintptr) {
	gap := g.newBox(1, 0)
	g.vertical(gap, 1)
	g.requestSize(gap, -1, 12)
	g.append(parent, gap)
}

func (g *gtkUI) makeBulletin() gtkBulletin {
	var b gtkBulletin
	b.root = g.newBox(1, 3)
	line := g.newBox(0, 8)
	b.headline = g.newButton("")
	g.style(b.headline, "bulletin")
	g.horizontal(b.headline, 1)
	box := g.newBox(0, 8)
	b.icon = g.powerIcon("audio-volume-high-symbolic")
	g.iconSize(b.icon, 16)
	g.style(b.icon, "noticeIcon")
	overlay := g.newOverlay()
	g.overlayContent(overlay, b.icon)
	b.unread = g.newBox(0, 0)
	g.style(b.unread, "noticeDot")
	g.valign(b.unread, 1)
	g.halign(b.unread, 2)
	g.addOverlay(overlay, b.unread)
	g.append(box, overlay)
	b.title = g.newLabel("")
	g.align(b.title, 0)
	g.ellipsize(b.title, 3)
	g.style(b.title, "bulletinTitle")
	g.append(box, b.title)
	g.buttonChild(b.headline, box)
	g.signal(b.headline, "clicked", g.click, 0, 0, 0)
	g.append(line, b.headline)
	b.date = g.newButton("")
	g.style(b.date, "bulletin")
	g.style(b.date, "bulletinDate")
	g.tip(b.date, tr("全部公告"))
	g.id[b.date] = "noticeAnnouncements"
	g.signal(b.date, "clicked", g.click, 0, 0, 0)
	g.append(line, b.date)
	g.append(b.root, line)
	b.article = g.newButton("")
	g.style(b.article, "bulletin")
	b.body = g.newLabel("")
	g.align(b.body, 0)
	g.wrap(b.body, 1)
	g.width(b.body, 2)
	g.ellipsize(b.body, 3)
	g.maxLines(b.body, 3)
	g.valign(b.body, 1)
	g.vertical(b.body, 1)
	g.style(b.body, "bulletinBody")
	g.buttonChild(b.article, b.body)
	g.signal(b.article, "clicked", g.click, 0, 0, 0)
	g.append(b.root, b.article)
	return b
}

func (g *gtkUI) homeBulletin(parent uintptr, s *homeSlide) {
	h := &g.home
	h.stack = g.newStack()
	h.current = s.index
	g.duration(h.stack, 320)
	for i := range h.pages {
		h.pages[i] = g.makeBulletin()
		g.stackAdd(h.stack, h.pages[i].root)
	}
	g.vertical(h.stack, 1)
	g.append(parent, h.stack)
	if s.count > 1 {
		dots := g.newBox(0, 1)
		g.halign(dots, 3)
		for i := 0; i < s.count; i++ {
			dot := g.newButton("")
			g.style(dot, "dot")
			pill := g.newBox(0, 0)
			g.style(pill, "pill")
			g.halign(pill, 3)
			g.valign(pill, 3)
			g.buttonChild(dot, pill)
			g.tip(dot, tr("公告")+" "+strconv.Itoa(i+1)+"/"+strconv.Itoa(s.count))
			g.id[dot] = "noticeRotate:" + strconv.Itoa(i)
			g.signal(dot, "clicked", g.click, 0, 0, 0)
			h.dots = append(h.dots, pill)
			g.append(dots, dot)
		}
		g.append(parent, dots)
	}
	g.updateBulletin(s)
}

func (g *gtkUI) updateBulletin(s *homeSlide) {
	h := &g.home
	if h.stack == 0 {
		return
	}
	if s.index != h.current {
		h.slot = 1 - h.slot
		// GTK_STACK_TRANSITION_TYPE_SLIDE_LEFT / RIGHT.
		direction := int32(2)
		if s.index < h.current && !(s.index == 0 && h.current == s.count-1) {
			direction = 3
		}
		g.transition(h.stack, direction)
		h.current = s.index
	}
	b := h.pages[h.slot]
	if s.article.Level == "urgent" {
		g.style(b.icon, "urgent")
	} else {
		g.removeStyle(b.icon, "urgent")
	}
	g.text(b.title, s.title())
	g.buttonText(b.date, s.dateLabel())
	g.text(b.body, s.text())
	if s.fresh() {
		g.visible(b.unread, 1)
	} else {
		g.visible(b.unread, 0)
	}
	g.id[b.article] = "noticeArticle:" + s.article.ID
	g.id[b.headline] = g.id[b.article]
	g.tip(b.headline, strings.TrimSpace(s.article.heading()+" · "+s.title()))
	for i, dot := range h.dots {
		if i == s.index {
			g.style(dot, "active")
		} else {
			g.removeStyle(dot, "active")
		}
	}
	g.stackPage(h.stack, b.root)
}
