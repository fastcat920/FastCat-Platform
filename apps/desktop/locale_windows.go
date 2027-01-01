package main

import (
	"fmt"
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

func deviceOSVersion() string {
	v := windows.RtlGetVersion()
	major := v.MajorVersion
	if major == 10 && v.BuildNumber >= 22000 {
		major = 11
	}
	return fmt.Sprintf("%d.%d.%d", major, v.MinorVersion, v.BuildNumber)
}
