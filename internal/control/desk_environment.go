package control

import (
	"regexp"
	"strings"
)

type deskEnvironment struct {
	Kind    string `json:"kind"`
	OS      string `json:"os"`
	Version string `json:"version"`
}

var deskVersions = regexp.MustCompile(`^[0-9]{1,9}(\.[0-9]{1,9}){0,3}$`)
var deskBrowsers = regexp.MustCompile(`\b(Edg|EdgiOS|EdgA|Edge|OPR|SamsungBrowser|Firefox|FxiOS|Chrome|CriOS|Version)/([0-9.]+)`)
var browserNames = map[string]string{"Edg": "Edge", "EdgiOS": "Edge", "EdgA": "Edge", "Edge": "Edge", "OPR": "Opera", "SamsungBrowser": "Samsung Internet", "Firefox": "Firefox", "FxiOS": "Firefox", "Chrome": "Chrome", "CriOS": "Chrome", "Version": "Safari"}

// Display only. Never persist raw User-Agent strings or use them for identity.
func messageEnvironment(q *request) deskEnvironment {
	p := reportedPlatform(q)
	if p != "" || q.device != "" {
		v := q.r.Header.Get("X-FCP-Version")
		if !deskVersions.MatchString(v) {
			v = ""
		}
		return deskEnvironment{"client", map[string]string{"android": "Android", "ios": "iOS", "macos": "macOS", "tvos": "tvOS", "windows": "Windows", "linux": "Linux"}[p], v}
	}
	e := deskEnvironment{Kind: "web"}
	ua := q.r.UserAgent()
	if len(ua) > 1024 {
		return e
	}
	switch {
	case strings.Contains(ua, "Android"):
		e.OS = "Android"
	case strings.Contains(ua, "iPad"):
		e.OS = "iPadOS"
	case strings.Contains(ua, "iPhone") || strings.Contains(ua, "iPod"):
		e.OS = "iOS"
	case strings.Contains(ua, "Windows"):
		e.OS = "Windows"
	case strings.Contains(ua, "Macintosh"):
		e.OS = "macOS"
	case strings.Contains(ua, "CrOS"):
		e.OS = "ChromeOS"
	case strings.Contains(ua, "Linux"):
		e.OS = "Linux"
	}
	for _, m := range deskBrowsers.FindAllStringSubmatch(ua, -1) {
		if !deskVersions.MatchString(m[2]) {
			continue
		}
		if m[1] == "Version" && (!strings.Contains(ua, "Safari/") || e.Version != "") {
			continue
		}
		e.Version = browserNames[m[1]] + " " + m[2]
		if m[1] != "Chrome" && m[1] != "Version" {
			break
		}
	}
	return e
}
