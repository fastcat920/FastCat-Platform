//go:build !android

package main

import (
	"context"
	"errors"
	"github.com/vishvananda/netlink"
	"golang.org/x/sys/unix"
	"net"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

func configureDNS() error {
	// Per-link configuration is discarded when the transient interface goes away.
	raw, e := os.ReadFile("/etc/resolv.conf")
	if e != nil {
		return e
	}
	found := false
	for _, line := range strings.Split(string(raw), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 || f[0] != "nameserver" {
			continue
		}
		if f[1] != "127.0.0.53" {
			return errors.New("requires systemd-resolved stub")
		}
		found = true
	}
	if !found {
		return errors.New("no system resolver")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, args := range [][]string{{"dns", "fastcat0", "100.69.0.2"}, {"domain", "fastcat0", "~."}, {"default-route", "fastcat0", "yes"}} {
		c := exec.CommandContext(ctx, "/usr/bin/resolvectl", args...)
		c.Env = []string{"LANG=C", "SYSTEMD_PAGER=cat"}
		c.Dir = "/"
		c.SysProcAttr = &syscall.SysProcAttr{AmbientCaps: []uintptr{unix.CAP_NET_ADMIN}}
		if e := c.Run(); e != nil {
			return e
		}
	}
	return nil
}

const table = 50640
const priority = 15500

func defaultPolicy(index int) (func(), error) {
	var added []*netlink.Rule
	release := func() {
		for _, r := range added {
			_ = netlink.RuleDel(r)
		}
	}
	// A bound uplink socket has an output interface. A route on fastcat0
	// cannot satisfy that lookup and the kernel proceeds to the main table.
	for _, cidr := range []string{"0.0.0.0/0", "::/0"} {
		ip, dst, _ := net.ParseCIDR(cidr)
		family := unix.AF_INET
		if ip.To4() == nil {
			family = unix.AF_INET6
		}
		rules, e := netlink.RuleList(family)
		if e != nil {
			release()
			return nil, e
		}
		for _, r := range rules {
			if r.Table == table || r.Priority == priority {
				release()
				return nil, errors.New("occupied policy")
			}
		}
		routes, e := netlink.RouteListFiltered(family, &netlink.Route{Table: table}, netlink.RT_FILTER_TABLE)
		if e != nil || len(routes) > 0 {
			release()
			return nil, errors.New("occupied route table")
		}
		if e = netlink.RouteAdd(&netlink.Route{Table: table, LinkIndex: index, Dst: dst, Scope: netlink.SCOPE_LINK}); e != nil {
			release()
			return nil, e
		}
		rule := netlink.NewRule()
		rule.Table = table
		rule.Priority = priority
		rule.Family = family
		rule.IifName = "lo"
		if e = netlink.RuleAdd(rule); e != nil {
			release()
			return nil, e
		}
		added = append(added, rule)
	}
	return release, nil
}
