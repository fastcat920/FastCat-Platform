//go:build !android

package uplink

import (
	"github.com/vishvananda/netlink"
	"golang.org/x/sys/unix"
	"net"
	"os"
	"strings"
)

func capture() (*binding, error) {
	index := func(addr string) int {
		rs, e := netlink.RouteGet(net.ParseIP(addr))
		if e != nil || len(rs) == 0 {
			return 0
		}
		i, e := net.InterfaceByIndex(rs[0].LinkIndex)
		if e != nil || i.Name == "fastcat0" || i.Flags&net.FlagUp == 0 {
			return 0
		}
		return i.Index
	}
	b := &binding{v4: index("1.1.1.1"), v6: index("2606:4700:4700::1111")}
	// Read the original upstream before resolved starts forwarding to our link.
	content, err := os.ReadFile("/run/systemd/resolve/resolv.conf")
	if err != nil {
		return nil, err
	}
	for _, line := range strings.Split(string(content), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 || fields[0] != "nameserver" {
			continue
		}
		ip := net.ParseIP(fields[1])
		if ip == nil || ip.IsLoopback() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() || ip.String() == "100.69.0.2" {
			continue
		}
		if ip.To4() != nil && b.v4 != 0 || ip.To4() == nil && b.v6 != 0 {
			b.dns = net.JoinHostPort(ip.String(), "53")
			return b, nil
		}
	}
	return nil, net.ErrClosed
}
func bind(fd uintptr, index int, v6 bool) error {
	iface, e := net.InterfaceByIndex(index)
	if e != nil {
		return e
	}
	return unix.BindToDevice(int(fd), iface.Name)
}
