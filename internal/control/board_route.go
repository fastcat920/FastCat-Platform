package control

import (
	"encoding/json"
	"fastcat.local/platform/api"
	"net/netip"
	"strconv"
	"strings"
)

// Keep original FC-Board values separate from the executable policy snapshot.
func compileBoard(p *api.EgressPolicy) error {
	b := p.Board
	b.Unsupported = ""
	p.Default = "direct"
	p.DNS = ""
	p.Rules = []api.EgressRule{}
	if b.Action == "default_out" {
		b.Match = []string{}
	}
	var values []string
	for _, v := range b.Match {
		if v = strings.TrimSpace(v); v != "" {
			values = append(values, v)
		}
	}
	if len(values) > 256 || len(values) == 0 && b.Action != "default_out" {
		return bad
	}
	b.Match = append([]string{}, values...)
	action := "deny"
	switch b.Action {
	case "group":
		if len(values) > 32 {
			return bad
		}
		b.Value = ""
		p.Default = "bundle:" + p.ID
		return nil
	case "block", "block_ip", "block_port", "protocol":
		b.Value = ""
	case "dns":
		if ip, e := netip.ParseAddr(b.Value); e == nil {
			b.Value = netip.AddrPortFrom(ip, 53).String()
		}
		if _, e := netip.ParseAddrPort(b.Value); e != nil {
			return bad
		}
		action = "dns:" + b.Value
	case "route", "route_ip", "default_out":
		if strings.HasPrefix(b.Value, "proxy:") || strings.HasPrefix(b.Value, "exit:") || strings.HasPrefix(b.Value, "pool:") {
			action = b.Value
		} else {
			var out map[string]json.RawMessage
			var protocol string
			if json.Unmarshal([]byte(b.Value), &out) != nil || json.Unmarshal(out["protocol"], &protocol) != nil || protocol == "" {
				return bad
			}
			if protocol != "freedom" && protocol != "blackhole" {
				return bad
			}
			delete(out, "tag")
			delete(out, "protocol")
			if settings, ok := out["settings"]; ok {
				var fields map[string]any
				if json.Unmarshal(settings, &fields) == nil && len(fields) == 0 {
					delete(out, "settings")
				}
			}
			if len(out) > 0 || protocol != "freedom" && protocol != "blackhole" {
				return bad
			} else if protocol == "freedom" {
				action = "direct"
			}
		}
		if b.Action == "default_out" {
			p.Default = action
		}
	default:
		return bad
	}
	for i, v := range values {
		r := api.EgressRule{Priority: i + 1, Action: action}
		switch b.Action {
		case "block_ip", "route_ip":
			if strings.HasPrefix(v, "geoip:") {
				r.Prefix = v
			} else if ip, e := netip.ParseAddr(v); e == nil {
				v = netip.PrefixFrom(ip, ip.BitLen()).String()
			}
			r.Prefix = v
		case "protocol":
			r.Network = strings.ToLower(v)
			if r.Network != "tcp" && r.Network != "udp" {
				b.Unsupported = "需要应用层协议识别"
				continue
			}
		case "block_port":
			a, z, ok := strings.Cut(v, "-")
			if !ok {
				z = a
			}
			from, e := strconv.ParseUint(a, 10, 16)
			to, f := strconv.ParseUint(z, 10, 16)
			if e != nil || f != nil || from == 0 || to < from {
				return bad
			}
			r.From = uint16(from)
			r.To = uint16(to)
		default:
			if strings.HasPrefix(v, "geosite:") {
				r.Domain = v
			} else if strings.HasPrefix(v, "domain:") {
				r.Domain = strings.TrimPrefix(v, "domain:")
				if strings.Contains(r.Domain, ":") {
					return bad
				}
			} else if strings.HasPrefix(v, "full:") || strings.HasPrefix(v, "regexp:") || strings.HasPrefix(v, "keyword:") {
				r.Domain = v
			} else if strings.Contains(v, ":") {
				return bad
			} else {
				r.Domain = "keyword:" + v
			}
		}
		p.Rules = append(p.Rules, r)
	}
	if b.Unsupported != "" {
		p.Default = "deny"
		p.Rules = []api.EgressRule{}
	}
	return nil
}
