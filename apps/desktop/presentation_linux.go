//go:build linux && !android

package main

import (
	"fmt"
	"runtime"
	"unsafe"

	"fastcat.local/platform/design/icons"
	"github.com/ebitengine/purego"
)

// GTK4 owns the widgets. Only change grid attachments when the column count
// changes. The positions come from the scroll viewport, not the last card width.
type gtkPlanShelf struct {
	scroll, grid, auth uintptr
	cards              []uintptr
	gridSize           planGrid
}

type gtkPresentation struct {
	plans                                           gtkPlanShelf
	newGrid                                         func() uintptr
	columns, rowGap, colGap, marginStart, marginEnd func(uintptr, int32)
	gridAttach                                      func(uintptr, uintptr, int32, int32, int32, int32)
	gridRemove                                      func(uintptr, uintptr)
	ref, sink                                       func(uintptr) uintptr
	widgetWidth                                     func(uintptr) int32
	settings                                        func() uintptr
	getValue                                        func(uintptr, string, *int32, uintptr)
	fontContext, fontDescription                    func(uintptr) uintptr
	fontSize, absoluteSize                          func(uintptr) int32
	fontDPI                                         func(uintptr) float64
	setProgramName                                  func(string)
	iconName                                        func(uintptr, string)
	surface                                         func(uintptr) uintptr
	listAppend                                      func(uintptr, uintptr) uintptr
	freeList                                        func(uintptr)
	setIcons                                        func(uintptr, uintptr)
	session                                         uintptr
	launcherCount                                   int
	flushBus                                        func(uintptr, uintptr, uintptr) int32
	getBus                                          func(int32, uintptr, uintptr) uintptr
	emit                                            func(uintptr, uintptr, string, string, string, uintptr, uintptr) int32
	variant                                         func(uintptr, string, uintptr, uintptr, uintptr) uintptr
	takeVariant                                     func(uintptr) uintptr
	freeVariant                                     func(uintptr)
}

func (g *gtkUI) bindPresentation(lib uintptr) error {
	for k, f := range map[string]any{
		"gtk_grid_new": &g.newGrid, "gtk_grid_attach": &g.gridAttach, "gtk_grid_remove": &g.gridRemove,
		"gtk_grid_set_column_homogeneous": &g.columns, "gtk_grid_set_column_spacing": &g.colGap, "gtk_grid_set_row_spacing": &g.rowGap,
		"gtk_widget_set_margin_start": &g.marginStart, "gtk_widget_set_margin_end": &g.marginEnd,
		"g_object_ref": &g.ref, "g_object_ref_sink": &g.sink, "gtk_widget_get_width": &g.widgetWidth,
		"gtk_settings_get_default": &g.settings, "g_object_get": &g.getValue,
		"gtk_widget_get_pango_context": &g.fontContext, "pango_context_get_font_description": &g.fontDescription, "pango_font_description_get_size": &g.fontSize,
		"pango_font_description_get_size_is_absolute": &g.absoluteSize, "pango_cairo_context_get_resolution": &g.fontDPI,
		"g_set_prgname": &g.setProgramName, "gtk_window_set_icon_name": &g.iconName, "gtk_native_get_surface": &g.surface,
		"g_list_append": &g.listAppend, "g_list_free": &g.freeList, "gdk_toplevel_set_icon_list": &g.setIcons,
		"g_bus_get_sync": &g.getBus, "g_dbus_connection_flush_sync": &g.flushBus,
		"g_dbus_connection_emit_signal": &g.emit, "g_variant_parse": &g.variant,
		"g_variant_take_ref": &g.takeVariant, "g_variant_unref": &g.freeVariant,
	} {
		p, err := purego.Dlsym(lib, k)
		if err != nil {
			return fmt.Errorf("Missing GTK function %s", k)
		}
		purego.RegisterFunc(f, p)
	}
	return nil
}

func (g *gtkUI) installTextScale() {
	style := g.provider()
	g.install(g.screen(), style, 600)
	settings := g.settings()
	apply := func() {
		// Sample an unparented label so our own window CSS never feeds back
		// into the next system setting. Point fonts also follow the Xft DPI.
		label := g.newLabel("M")
		ctx := g.fontContext(label)
		desc := g.fontDescription(ctx)
		size := float64(g.fontSize(desc)) / 1024
		if g.absoluteSize(desc) == 0 {
			dpi := g.fontDPI(ctx)
			if dpi <= 0 {
				var xft int32
				g.getValue(settings, "gtk-xft-dpi", &xft, 0)
				dpi = float64(xft) / 1024
			}
			if dpi <= 0 {
				dpi = 96
			}
			size *= dpi / 72
		}
		// Sink the initial floating reference before releasing this sample.
		g.sink(label)
		g.unref(label)
		scale := textPercent(int(size*100/14 + 0.5))
		g.css(style, fmt.Sprintf("window {font-size:%.2fpx;}", float64(scale)*14/100), -1)
	}
	apply()
	change := purego.NewCallback(func(_, _, _ uintptr) { apply() })
	g.signal(settings, "notify::gtk-xft-dpi", change, 0, 0, 0)
	g.signal(settings, "notify::gtk-font-name", change, 0, 0, 0)
	g.unref(style)
}

func (g *gtkUI) planContainer(parent uintptr, index int) uintptr {
	p := &g.plans
	if p.grid == 0 {
		p.grid = g.newGrid()
		g.columns(p.grid, 1)
		g.colGap(p.grid, fcActionGap)
		g.rowGap(p.grid, fcActionGap)
		g.append(parent, p.grid)
	}
	if index > len(p.cards) {
		card := g.newBox(1, fcActionGap)
		g.style(card, "planCard")
		g.gridAttach(p.grid, card, 0, int32(index-1), 1, 1)
		p.cards = append(p.cards, card)
	}
	return p.cards[index-1]
}

func (g *gtkUI) layoutPlans() {
	if g.plans.auth != 0 {
		pad := max(0, (int(g.widgetWidth(g.plans.scroll))-64-authFormWidth)/2)
		g.marginStart(g.plans.auth, int32(pad))
		g.marginEnd(g.plans.auth, int32(pad))
		return
	}
	if g.home.panel != 0 {
		width := g.widgetWidth(g.plans.scroll)
		pad := max(16, (width-homeWidth)/2)
		g.marginStart(g.home.panel, pad)
		g.marginEnd(g.home.panel, pad)
		return
	}
	p := &g.plans
	if p.grid == 0 {
		return
	}
	// .workspace has 32px padding on each side. The smaller width accounts
	// for scrollbars without getting stuck at the old allocation on shrink.
	space := min(int(g.widgetWidth(g.content)), int(g.widgetWidth(p.scroll))-64)
	if space <= 0 {
		return
	}
	next := fitPlans(space, len(p.cards), fcPlanMin, fcPlanMax, fcActionGap)
	if next == p.gridSize {
		return
	}
	if next.columns != max(1, p.gridSize.columns) {
		for _, card := range p.cards {
			g.ref(card)
			g.gridRemove(p.grid, card)
		}
		for i, card := range p.cards {
			g.gridAttach(p.grid, card, int32(i%next.columns), int32(i/next.columns), 1, 1)
			g.unref(card)
		}
	}
	g.marginStart(p.grid, int32(next.offset))
	g.marginEnd(p.grid, int32(space-next.offset-next.columns*next.card-(next.columns-1)*fcActionGap))
	p.gridSize = next
}

func (g *gtkUI) setWindowIcon() {
	surface := g.surface(g.win)
	if surface == 0 {
		return
	}
	data := icons.Large
	b := g.bytes(unsafe.Pointer(&data[0]), uintptr(len(data)))
	runtime.KeepAlive(data)
	img := g.texture(b, 0)
	g.freeBytes(b)
	if img == 0 {
		return
	}
	list := g.listAppend(0, img)
	g.setIcons(surface, list)
	g.freeList(list)
	g.unref(img)
}

// Send only a number over the existing desktop session bus. On desktops
// without LauncherEntry support this signal is simply ignored.
func (g *gtkUI) updateLauncher(total int) {
	total = max(0, total)
	if g.launcherCount == total {
		return
	}
	if g.session == 0 {
		g.session = g.getBus(2, 0, 0) // G_BUS_TYPE_SESSION
		if g.session == 0 {
			return
		}
	}
	text := fmt.Sprintf("('application://fastcat.desktop', {'count': <int64 %d>, 'count-visible': <%t>})", total, total > 0)
	v := g.variant(0, text, 0, 0, 0)
	if v != 0 {
		g.takeVariant(v)
		if g.emit(g.session, 0, "/com/fastcat/Launcher", "com.canonical.Unity.LauncherEntry", "Update", v, 0) != 0 {
			g.launcherCount = total
		}
		g.freeVariant(v)
	}
}

func (g *gtkUI) closeLauncher() {
	if g.session != 0 {
		g.updateLauncher(0)
		// D-Bus emits asynchronously. Drain the final clear before the
		// process exits, keeping all regular UI updates nonblocking.
		g.flushBus(g.session, 0, 0)
		g.unref(g.session)
		g.session = 0
	}
}
