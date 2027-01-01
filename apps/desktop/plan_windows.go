package main

import (
	"strconv"
	"unicode/utf16"
	"unsafe"

	"fastcat.local/platform/sdk/plantext"
	"golang.org/x/sys/windows"
)

var richEdit = windows.NewLazySystemDLL("Msftedit.dll")

// PARAFORMAT as used by EM_SETPARAFORMAT, dimensions in twips.
type paragraphFormat struct {
	size, mask                       uint32
	numbering, reserved              uint16
	startIndent, rightIndent, offset int32
	alignment, tabCount              uint16
	tabs                             [32]int32
}

type charFormat struct {
	size, mask, effects uint32
	height, offset      int32
	color               uint32
	charset, pitch      byte
	face                [32]uint16
}

// RichEdit positions count UTF-16 code units and one CR per paragraph.
func runEnd(start int, r plantext.Run) int {
	return start + len(utf16.Encode([]rune(r.Text)))
}

func (v *winUI) formatPlan(c *widget) {
	const (
		setBackground = 0x443
		setFormat     = 0x444
		setParagraph  = 0x447
		setEventMask  = 0x445
		setSelection  = 0xb1
	)
	if c.r.inCard() {
		send.Call(c.hwnd, setBackground, 0, v.colors.card)
	} else if v.brush != 0 {
		send.Call(c.hwnd, setBackground, 0, v.bg)
	}
	sizes := [...]int32{240, 480, 408, 348, 295, 257, 221} // twips
	start := 0
	for _, r := range c.r.runs {
		end := runEnd(start, r)
		f := charFormat{mask: 0x80000000 | 1 | 2 | 4 | 32, height: sizes[0]}
		f.size = uint32(unsafe.Sizeof(f))
		if r.Heading > 0 && r.Heading < len(sizes) {
			f.height = sizes[r.Heading]
		}
		f.height = (f.height*int32(textPercent(v.textScale)) + 50) / 100
		if r.Bold {
			f.effects |= 1
		}
		if r.Italic {
			f.effects |= 2
		}
		if v.brush != 0 {
			f.mask |= 0x40000000
			f.color = uint32(v.fg)
		}
		color := yn(v.theme == "dark", r.Dark, r.Light)
		if r.Link != "" {
			f.effects |= 4 | 32
			if color == "" {
				color = yn(v.theme == "dark", "#81b6ff", "#1763df")
			}
		}
		if len(color) == 7 {
			if rgb, err := strconv.ParseUint(color[1:], 16, 24); err == nil {
				f.mask |= 0x40000000
				f.color = uint32((rgb&255)<<16 | rgb&0xff00 | rgb>>16)
			}
		}
		send.Call(c.hwnd, setSelection, uintptr(start), uintptr(end))
		send.Call(c.hwnd, setFormat, 1, uintptr(unsafe.Pointer(&f)))
		para := paragraphFormat{mask: 8, alignment: 1} // PFM_ALIGNMENT, PFA_LEFT
		switch r.Align {
		case "right":
			para.alignment = 2
		case "center":
			para.alignment = 3
		}
		para.size = uint32(unsafe.Sizeof(para))
		send.Call(c.hwnd, setParagraph, 0, uintptr(unsafe.Pointer(&para)))
		start = end
	}
	send.Call(c.hwnd, setSelection, 0, 0)
	send.Call(c.hwnd, setEventMask, 0, 0x40000|0x04000000) // ENM_REQUESTRESIZE | ENM_LINK
}

func (v *winUI) planNotification(id, ptr uintptr) {
	if id < 1000 || id-1000 >= uintptr(len(v.rows)) || ptr == 0 {
		return
	}
	c := &v.rows[id-1000]
	if c.r.kind != "planText" {
		return
	}
	type header struct {
		hwnd, id uintptr
		code     uint32
	}
	var notification struct {
		header
		bounds rect
	}
	var copied uintptr
	size := unsafe.Sizeof(notification)
	if windows.ReadProcessMemory(windows.CurrentProcess(), ptr, (*byte)(unsafe.Pointer(&notification)), size, &copied) != nil || copied != size || notification.hwnd != c.hwnd {
		return
	}
	switch notification.code {
	case 0x701: // EN_REQUESTRESIZE
		if w := int(notification.bounds.right - notification.bounds.left); c.planWidth == 0 && w > 0 {
			c.planWidth = w + v.dp(4)
		}
		if h := int(notification.bounds.bottom); h > 0 && h < 1<<20 {
			c.h = h + v.dp(4)
		}
	case 0x70b: // EN_LINK. The message follows NMHDR.
		if notification.bounds.left != 0x202 {
			return
		} // WM_LBUTTONUP
		var pos point
		user.NewProc("GetCursorPos").Call(uintptr(unsafe.Pointer(&pos)))
		user.NewProc("ScreenToClient").Call(c.hwnd, uintptr(unsafe.Pointer(&pos)))
		index, _, _ := send.Call(c.hwnd, 0x427, 0, uintptr(unsafe.Pointer(&pos))) // EM_CHARFROMPOS
		start := 0
		for _, r := range c.r.runs {
			end := runEnd(start, r)
			if index >= uintptr(start) && index < uintptr(end) {
				if link := plantext.Link(r.Link); link != "" {
					_ = openLink(link)
				}
				return
			}
			start = end
		}
	}
}
