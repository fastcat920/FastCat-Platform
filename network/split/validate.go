package split

import (
	"net/netip"
	"strings"
)

func ValidName(v string) bool {
	if v == "" || len(v) > 253 {
		return false
	}
	if _, e := netip.ParseAddr(v); e == nil {
		return false
	}
	for label := range strings.SplitSeq(v, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
	}
	return true
}
func ValidRange(p netip.Prefix, i int) bool {
	a := p.Addr()
	return p.IsValid() && a.Is4() == (i == 1) && !a.Is4In6() && a.IsGlobalUnicast() && !a.IsPrivate() && p == p.Masked() && ((i == 1 && p.Bits() >= 8) || (i == 2 && p.Bits() >= 16))
}
