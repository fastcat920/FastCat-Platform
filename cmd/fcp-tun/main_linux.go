//go:build !android

// fcp-tun creates one ephemeral split-tunnel adapter. It accepts no client
// configuration, executes no external commands and cannot set a default route.
package main

import (
	"errors"
	"net"
	"os"

	"github.com/vishvananda/netlink"
	"golang.org/x/sys/unix"
)

func main() {
	if len(os.Args) != 1 || setup() != nil {
		os.Exit(1)
	}
}
func setup() error {
	const name = "fastcat0"
	invalid := errors.New("invalid helper channel")
	if v, e := unix.GetsockoptInt(3, unix.SOL_SOCKET, unix.SO_TYPE); e != nil || v != unix.SOCK_SEQPACKET {
		return invalid
	}
	if _, e := unix.GetsockoptUcred(3, unix.SOL_SOCKET, unix.SO_PEERCRED); e != nil {
		return invalid
	}
	fd, e := unix.Open("/dev/net/tun", unix.O_RDWR|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if e != nil {
		return e
	}
	defer unix.Close(fd)
	ifr, e := unix.NewIfreq(name)
	if e != nil {
		return e
	}
	ifr.SetUint16(unix.IFF_TUN | unix.IFF_NO_PI | unix.IFF_TUN_EXCL)
	if e = unix.IoctlIfreq(fd, unix.TUNSETIFF, ifr); e != nil {
		return e
	}
	adapter, e := netlink.LinkByName(name)
	if e != nil {
		return e
	}
	if e = netlink.LinkSetMTU(adapter, 1400); e != nil {
		return e
	}
	if e = netlink.LinkSetUp(adapter); e != nil {
		return e
	}
	for _, cidr := range []string{"100.69.0.1/32", "fd52:fc::1/128"} {
		a, e := netlink.ParseAddr(cidr)
		if e != nil {
			return e
		}
		if a.IP.To4() == nil {
			a.Flags = unix.IFA_F_NODAD
		}
		if e = netlink.AddrAdd(adapter, a); e != nil {
			return e
		}
	}
	for _, cidr := range []string{"100.69.0.2/32", "198.18.0.0/15", "fd52:fc:1::/96"} {
		_, target, e := net.ParseCIDR(cidr)
		if e != nil {
			return e
		}
		// Never replace or delete an existing route owned by another service.
		if e = netlink.RouteAdd(&netlink.Route{LinkIndex: adapter.Attrs().Index, Dst: target, Scope: netlink.SCOPE_LINK}); e != nil {
			return e
		}
	}
	return unix.Sendmsg(3, []byte{1}, unix.UnixRights(fd), nil, unix.MSG_DONTWAIT|unix.MSG_NOSIGNAL)
}
