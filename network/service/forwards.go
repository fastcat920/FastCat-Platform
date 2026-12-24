package service

import (
	"context"
	"fastcat.local/platform/api"
	"fastcat.local/platform/network/front"
	"io"
	"net"
	"net/netip"
	"strconv"
	"sync/atomic"
	"time"
)

func serveForward(ctx context.Context, r api.ForwardRule, live *atomic.Bool) {
	lookup, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	ips, e := net.DefaultResolver.LookupNetIP(lookup, "ip", r.Address)
	if e != nil {
		return
	}
	local, _ := net.InterfaceAddrs()
	for _, ip := range ips {
		ip = ip.Unmap()
		if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.Zone() != "" || netip.MustParsePrefix("100.64.0.0/10").Contains(ip) || netip.MustParsePrefix("198.18.0.0/15").Contains(ip) {
			continue
		}
		self := false
		for _, a := range local {
			if p, e := netip.ParsePrefix(a.String()); e == nil && p.Addr().Unmap() == ip {
				self = true
			}
		}
		if self {
			continue
		}
		target := net.JoinHostPort(ip.String(), strconv.Itoa(r.Destination))
		bind := ":" + strconv.Itoa(r.Port)
		if r.Protocol == "udp" {
			ln, e := net.ListenPacket("udp", bind)
			if e != nil {
				return
			}
			live.Store(true)
			_ = (&front.Forwarder{Target: target, PlainUDP: true}).Run(ctx, ln)
			return
		}
		ln, e := net.Listen("tcp", bind)
		if e != nil {
			return
		}
		live.Store(true)
		serveStreams(ctx, ln, target)
		return
	}
}
func serveStreams(ctx context.Context, ln net.Listener, target string) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	context.AfterFunc(ctx, func() { ln.Close() })
	slots := make(chan struct{}, 512)
	for {
		a, e := ln.Accept()
		if e != nil {
			return
		}
		select {
		case slots <- struct{}{}:
		default:
			a.Close()
			continue
		}
		go func() {
			defer func() { a.Close(); <-slots }()
			b, e := (&net.Dialer{Timeout: 8 * time.Second}).DialContext(ctx, "tcp", target)
			if e != nil {
				return
			}
			defer b.Close()
			stop := context.AfterFunc(ctx, func() { a.Close(); b.Close() })
			defer stop()
			done := make(chan struct{})
			go func() { defer close(done); io.Copy(b, a); b.(*net.TCPConn).CloseWrite() }()
			io.Copy(a, b)
			a.(*net.TCPConn).CloseWrite()
			a.SetReadDeadline(time.Now().Add(30 * time.Second))
			<-done
		}()
	}
}
