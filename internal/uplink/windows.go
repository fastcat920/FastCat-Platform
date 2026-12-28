//go:build windows

package uplink

import (
	"golang.org/x/sys/windows"
	"math/bits"
	"net"
	"unsafe"
)

func capture() (*binding, error) {
	best := windows.NewLazySystemDLL("iphlpapi.dll").NewProc("GetBestInterfaceEx")
	// Route queries only, no data is sent to either address.
	four := windows.RawSockaddrInet4{Family: windows.AF_INET, Addr: [4]byte{1, 1, 1, 1}}
	six := windows.RawSockaddrInet6{Family: windows.AF_INET6, Addr: [16]byte{0x26, 6, 0x47, 0x00, 0x47, 0x00, 15: 0x11}}
	index := func(addr unsafe.Pointer) int {
		var n uint32
		if r, _, _ := best.Call(uintptr(addr), uintptr(unsafe.Pointer(&n))); r != 0 {
			return 0
		}
		i, e := net.InterfaceByIndex(int(n))
		if e != nil || i.Name == "FastCatTun" || i.Flags&net.FlagUp == 0 {
			return 0
		}
		return int(n)
	}
	b := &binding{v4: index(unsafe.Pointer(&four)), v6: index(unsafe.Pointer(&six))}
	if b.v4 == 0 && b.v6 == 0 {
		return nil, net.ErrClosed
	}
	return b, nil
}
func bind(fd uintptr, index int, v6 bool) error {
	// IP_UNICAST_IF is network byte order; IPV6_UNICAST_IF uses host order.
	if v6 {
		return windows.SetsockoptInt(windows.Handle(fd), windows.IPPROTO_IPV6, 31, index)
	}
	return windows.SetsockoptInt(windows.Handle(fd), windows.IPPROTO_IP, 31, int(bits.ReverseBytes32(uint32(index))))
}
