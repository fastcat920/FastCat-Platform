package main

import (
	"golang.org/x/sys/windows"
	"unsafe"
)

var notifyIcon = windows.NewLazySystemDLL("shell32.dll").NewProc("Shell_NotifyIconW")

const desktopAlert = 0x8000 + 90

type alertIcon struct {
	Size               uint32
	Window             uintptr
	ID, Flags, Message uint32
	Icon               uintptr
	Tip                [128]uint16
	State, Mask        uint32
	Info               [256]uint16
	Timeout            uint32
	Title              [64]uint16
	Style              uint32
	GUID               windows.GUID
	Balloon            uintptr
}

func (v *winUI) dropNotice() {
	ic := alertIcon{Window: v.window, ID: 1}
	ic.Size = uint32(unsafe.Sizeof(ic))
	notifyIcon.Call(2, uintptr(unsafe.Pointer(&ic)))
}
func (v *winUI) alertNotice() {
	icon, _, _ := user.NewProc("LoadIconW").Call(0, 32512)
	ic := alertIcon{Window: v.window, ID: 1, Flags: 1 | 2 | 4 | 16, Message: desktopAlert, Icon: icon, Style: 1 | 0x80}
	ic.Size = uint32(unsafe.Sizeof(ic))
	copy(ic.Tip[:], windows.StringToUTF16("FastCat"))
	copy(ic.Title[:], windows.StringToUTF16("FastCat"))
	copy(ic.Info[:], windows.StringToUTF16(tr("消息已更新")))
	// Update a pending balloon instead of creating another tray entry.
	if ok, _, _ := notifyIcon.Call(1, uintptr(unsafe.Pointer(&ic))); ok == 0 {
		notifyIcon.Call(0, uintptr(unsafe.Pointer(&ic)))
	}
}
