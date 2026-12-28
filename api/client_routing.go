package api

import (
	"encoding/json"
	"fastcat.local/platform/network/split"
	"net/netip"
	"strings"
)

type ClientRouting struct {
	Revision      int64        `json:"revision"`
	Default       string       `json:"default"`
	Config        split.Config `json:"config"`
	DisableCustom bool         `json:"disableCustom"`
}

func (r ClientRouting) Valid() bool {
	if r.Revision < 1 || (r.Default != "global" && r.Default != "rule") || len(r.Config.Rules) > 128 {
		return false
	}
	seen := map[string]bool{}
	for _, v := range r.Config.Rules {
		h := v.Host
		if seen[h] || strings.ToLower(h) != h {
			return false
		}
		seen[h] = true
		if ip, e := netip.ParseAddr(h); e == nil {
			if ip.Zone() != "" || ip.Unmap().String() != h {
				return false
			}
		} else if n, e := netip.ParsePrefix(h); e == nil {
			if n.Masked().String() != h || n.Addr().Is4In6() || n.Bits() == 0 {
				return false
			}
		} else if !CheckTargets([]DiagnosticTarget{{Name: "rule", Host: h, Path: "/"}}) {
			return false
		}
	}
	return true
}
func (r ClientRouting) Digest() string { b, _ := json.Marshal(r); return Hash(b) }
