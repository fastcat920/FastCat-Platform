package main

import (
	"math"
	"strconv"
	"syscall"
	"unsafe"

	_ "fastcat.local/platform/design/icons" // RT_GROUP_ICON 1, both Windows architectures
	"golang.org/x/sys/windows"
)

type winLauncher struct {
	bigIcon, smallIcon uintptr
	taskbarReady       uint32
	comInitialized     bool
	taskbar            *taskbarList
}

// ITaskbarList3 inherits IUnknown, ITaskbarList, and ITaskbarList2.
type taskbarList struct {
	table *struct {
		queryInterface, addRef, release uintptr
		init                            uintptr
		other                           [14]uintptr
		setOverlayIcon                  uintptr
	}
}

func (v *winUI) prepareLauncher() {
	load := func(metric uintptr) uintptr {
		size, _, _ := user.NewProc("GetSystemMetrics").Call(metric)
		// LoadImageW selects the closest high-resolution icon in the group.
		h, _, _ := user.NewProc("LoadImageW").Call(v.owner, 1, 1, size, size, 0x8000) // LR_SHARED
		return h
	}
	v.bigIcon = load(11)
	v.smallIcon = load(49)
	err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED)
	v.comInitialized = err == nil || err == syscall.Errno(1)
	if !v.comInitialized {
		return
	}
	id, _, _ := user.NewProc("RegisterWindowMessageW").Call(uintptr(unsafe.Pointer(wide("TaskbarButtonCreated"))))
	v.taskbarReady = uint32(id)
}

// Explorer creates the taskbar button asynchronously and may recreate it
// after a restart. Reapply the current count, not a cached delta.
func (v *winUI) connectTaskbar() {
	v.releaseTaskbar()
	cls, _ := windows.GUIDFromString("{56FDF344-FD6D-11D0-958A-006097C9A090}")
	iid, _ := windows.GUIDFromString("{EA1AFB91-9E28-4B86-90E9-9E9F8A5EEFAF}")
	var list *taskbarList
	hr, _, _ := windows.NewLazySystemDLL("ole32.dll").NewProc("CoCreateInstance").Call(
		uintptr(unsafe.Pointer(&cls)), 0, 1, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&list)))
	if int32(hr) < 0 || list == nil {
		return
	}
	v.taskbar = list
	if result, _, _ := syscall.SyscallN(list.table.init, uintptr(unsafe.Pointer(list))); int32(result) < 0 {
		v.releaseTaskbar()
		return
	}
	v.showBadge(v.badges.count("home"))
}

func (v *winUI) releaseTaskbar() {
	if b := v.taskbar; b != nil {
		v.taskbar = nil
		syscall.SyscallN(b.table.release, uintptr(unsafe.Pointer(b)))
	}
}
func (v *winUI) closeLauncher() {
	v.releaseTaskbar()
	if v.comInitialized {
		windows.CoUninitialize()
	}
}

func (v *winUI) showBadge(total int) {
	b := v.taskbar
	if b == nil {
		return
	}
	var icon uintptr
	if total > 0 {
		icon = badgeIcon(badgeText(total))
		if icon != 0 {
			defer user.NewProc("DestroyIcon").Call(icon)
		}
	}
	syscall.SyscallN(b.table.setOverlayIcon, uintptr(unsafe.Pointer(b)), v.window, icon, uintptr(unsafe.Pointer(wide(strconv.Itoa(total)))))
}

// Draw a small antialiased number at twice the taskbar resolution. Supply
// a 32-bit premultiplied icon; the shell controls its position and scaling.
func badgeIcon(text string) uintptr {
	const n = 36
	dc, _, _ := gdi.NewProc("CreateCompatibleDC").Call(0)
	if dc == 0 {
		return 0
	}
	defer gdi.NewProc("DeleteDC").Call(dc)
	info := [11]uint32{40, n, n, 1 | 32<<16}
	var pixels *[n * n]uint32
	bitmap, _, _ := gdi.NewProc("CreateDIBSection").Call(dc, uintptr(unsafe.Pointer(&info)), 0, uintptr(unsafe.Pointer(&pixels)), 0, 0)
	if bitmap == 0 || pixels == nil {
		return 0
	}
	defer deleteObject.Call(bitmap)
	prev, _, _ := selectObject.Call(dc, bitmap)
	font := winfont([]int{0, 26, 22, 15}[len(text)], 700)
	prevFont, _, _ := selectObject.Call(dc, font)
	gdi.NewProc("SetBkMode").Call(dc, 1)
	gdi.NewProc("SetTextColor").Call(dc, 0xffffff)
	box := rect{right: n, bottom: n}
	drawText.Call(dc, uintptr(unsafe.Pointer(wide(text))), ^uintptr(0), uintptr(unsafe.Pointer(&box)), 0x825)
	gdi.NewProc("GdiFlush").Call()
	selectObject.Call(dc, prevFont)
	deleteObject.Call(font)
	selectObject.Call(dc, prev)
	for i, p := range pixels {
		x, y := float64(i%n)+0.5-n/2, float64(i/n)+0.5-n/2
		a := uint32(min(1.0, max(0.0, n/2-math.Hypot(x, y))) * 255)
		ink := ((p & 255) + (p >> 8 & 255) + (p >> 16 & 255)) / 3
		channel := func(base uint32) uint32 { return (base + (255-base)*ink/255) * a / 255 }
		pixels[i] = a<<24 | channel(205)<<16 | channel(41)<<8 | channel(61)
	}
	mask, _, _ := gdi.NewProc("CreateBitmap").Call(n, n, 1, 1, 0)
	if mask == 0 {
		return 0
	}
	defer deleteObject.Call(mask)
	data := struct {
		icon, x, y  uint32
		mask, color uintptr
	}{1, 0, 0, mask, bitmap}
	h, _, _ := user.NewProc("CreateIconIndirect").Call(uintptr(unsafe.Pointer(&data)))
	return h
}
