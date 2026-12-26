package main

import (
	"golang.org/x/sys/windows"
	"unsafe"
)

func userLocale() string {
	var buf [85]uint16
	n, _, _ := kernel.NewProc("GetUserDefaultLocaleName").Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 {
		return ""
	}
	return windows.UTF16ToString(buf[:])
}
