// Package entry centralizes origin validation for platform links and the
// optional split-host edge. Public paths are always built by the platform.
package entry

import (
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

var label = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$`)

// Origin returns only a canonical origin. HTTP is strictly for local tests.
func Origin(raw string, local bool) (string, bool) {
	u, e := url.Parse(raw)
	if e != nil || len(raw) > 320 || u.User != nil || u.Hostname() == "" || u.Opaque != "" || u.RawQuery != "" || u.ForceQuery || u.Path != "" || u.Fragment != "" || strings.ContainsAny(raw, "\\#\t\n %") || u.String() != raw || strings.HasSuffix(u.Host, ":") {
		return "", false
	}
	host := strings.ToLower(u.Hostname())
	if u.Scheme != "https" && !(local && u.Scheme == "http" && (host == "localhost" || host == "127.0.0.1" || host == "::1")) {
		return "", false
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if ip.Zone() != "" || ip.Is4In6() {
			return "", false
		}
		host = ip.String()
		if ip.Is6() {
			host = "[" + host + "]"
		}
	} else {
		if len(host) > 253 || strings.ContainsAny(u.Host, "[]") {
			return "", false
		}
		parts := strings.Split(host, ".")
		for _, part := range parts {
			if !label.MatchString(part) {
				return "", false
			}
		}
		// Reject ambiguous numeric addresses which browsers interpret as IPv4.
		last := parts[len(parts)-1]
		if _, err := strconv.ParseUint(last, 10, 64); err == nil || strings.HasPrefix(last, "0x") {
			return "", false
		}
	}
	if p := u.Port(); p != "" {
		n, e := strconv.Atoi(p)
		if e != nil || n <= 0 || n > 65535 || strconv.Itoa(n) != p {
			return "", false
		}
		if !(n == 443 && u.Scheme == "https" || n == 80 && u.Scheme == "http") {
			host += ":" + p
		}
	}
	return u.Scheme + "://" + host, true
}
