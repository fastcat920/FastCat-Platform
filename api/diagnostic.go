package api

import (
	"net"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

type DiagnosticTarget struct {
	Name string `json:"name"`
	Host string `json:"host"`
	Path string `json:"path"`
}

var hostPart = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
var diagnosticPath = regexp.MustCompile(`^/[A-Za-z0-9/_-]{0,127}$`)

// Only operator-selected, credential-free HTTPS endpoints. The client has
// no RPC that accepts arbitrary destinations, request headers or cookies.
func CheckTargets(rows []DiagnosticTarget) bool {
	if len(rows) > 6 {
		return false
	}
	seen := map[string]bool{}
	for _, r := range rows {
		if seen[r.Name] || len(r.Name) > 64 || !utf8.ValidString(r.Name) || strings.TrimSpace(r.Name) != r.Name || r.Name == "" || strings.IndexFunc(r.Name, func(c rune) bool { return !unicode.IsPrint(c) }) != -1 {
			return false
		}
		seen[r.Name] = true
		if !diagnosticPath.MatchString(r.Path) || strings.Contains(r.Path, "//") || len(r.Host) > 253 || net.ParseIP(r.Host) != nil {
			return false
		}
		labels := strings.Split(r.Host, ".")
		if len(labels) < 2 {
			return false
		}
		for _, l := range labels {
			if !hostPart.MatchString(l) {
				return false
			}
		}
		tld := labels[len(labels)-1]
		if len(tld) < 2 || tld == "local" || tld == "localhost" || tld == "internal" || tld[0] < 'a' {
			return false
		}
	}
	return true
}
