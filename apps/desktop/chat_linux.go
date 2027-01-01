//go:build linux && !android

package main

import "golang.org/x/sys/unix"

type chatPicker struct {
	chooseImage             func(string, uintptr, int32, uintptr, uintptr) uintptr
	newImageFilter          func() uintptr
	filterMime              func(uintptr, string)
	attachFilter            func(uintptr, uintptr)
	selectedImage           func(uintptr) uintptr
	getImagePath            func(uintptr) *byte
	freeImagePath           func(*byte)
	showPicker              func(uintptr)
	onPhotoResponse, dialog uintptr
	thread                  string
	round                   int64
}

func (g *gtkUI) chatText() string {
	if field := g.fields["text"]; field != 0 {
		return g.get(field)
	}
	return ""
}

func (g *gtkUI) openPhoto() {
	if g.dialog != 0 || g.w == nil || g.fields["file"] == 0 || g.w.current.section != "support" {
		return
	}
	d := g.chooseImage(tr("添加图片"), g.win, 0, 0, 0)
	if d == 0 {
		return
	}
	g.dialog = d
	g.thread, g.round = g.w.current.chat.Thread, g.w.current.chatRound
	f := g.newImageFilter()
	g.filterMime(f, "image/jpeg")
	g.filterMime(f, "image/png")
	g.attachFilter(d, f) // GTK takes ownership of this floating filter.
	g.signal(d, "response", g.onPhotoResponse, 0, 0, 0)
	g.showPicker(d)
}

func (g *gtkUI) photoResponse(dialog uintptr, response int32, _ uintptr) {
	defer g.unref(dialog)
	g.dialog = 0
	if response != -3 || g.w == nil || g.w.closing || g.w.current.section != "support" || g.fields["file"] == 0 ||
		g.thread != g.w.current.chat.Thread || g.round != g.w.current.chatRound {
		return
	}
	file := g.selectedImage(dialog)
	if file == 0 {
		return
	}
	defer g.unref(file)
	path := g.getImagePath(file)
	if path == nil {
		return
	}
	defer g.freeImagePath(path)
	g.set(g.fields["file"], unix.BytePtrToString(path))
}

func (g *gtkUI) chatMessage(parent uintptr, r item) {
	row := g.newBox(0, 0)
	own := r.detail == "outgoing"
	if own {
		g.halign(row, 2)
	} else {
		g.halign(row, 1)
	}
	tail := func(style string) {
		v := g.newBox(0, 0)
		g.style(v, style)
		g.valign(v, 2)
		g.requestSize(v, 8, 9)
		g.append(row, v)
	}
	if !own && r.bubbleTail {
		tail("tailIn")
	}
	body := g.label(row, r.text, "label")
	g.style(body, r.detail)
	if r.bubbleTail {
		g.style(body, "end")
	}
	if own && r.bubbleTail {
		tail("tailOut")
	}
	g.append(parent, row)
}
