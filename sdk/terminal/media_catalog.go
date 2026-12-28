package terminal

import (
	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/client"
	"regexp"
	"slices"
	"strings"
)

// Fixed public web probes from FastCatAPP. No login, playback or redirect following.
var builtins = []api.DiagnosticTarget{
	{Name: "Netflix", Host: "www.netflix.com", Path: "/title/70143836"},
	{Name: "Disney+", Host: "www.disneyplus.com", Path: "/"},
	{Name: "YouTube Premium", Host: "www.youtube.com", Path: "/premium"},
	{Name: "Prime Video", Host: "www.primevideo.com", Path: "/"},
	{Name: "Max", Host: "www.max.com", Path: "/"},
	{Name: "Apple TV+", Host: "tv.apple.com", Path: "/"},
	{Name: "BBC iPlayer", Host: "www.bbc.co.uk", Path: "/iplayer"},
	{Name: "DAZN", Host: "www.dazn.com", Path: "/"},
	{Name: "Crunchyroll", Host: "www.crunchyroll.com", Path: "/"},
	{Name: "TikTok", Host: "www.tiktok.com", Path: "/explore"},
	{Name: "ChatGPT", Host: "chatgpt.com", Path: "/"},
	{Name: "Claude", Host: "claude.ai", Path: "/"},
	{Name: "Gemini", Host: "gemini.google.com", Path: "/"},
	{Name: "Microsoft Copilot", Host: "copilot.microsoft.com", Path: "/"},
	{Name: "Grok", Host: "grok.com", Path: "/"},
	{Name: "Google AI Studio", Host: "aistudio.google.com", Path: "/welcome"},
}

func mediaCatalog(custom []api.DiagnosticTarget) []api.DiagnosticTarget {
	out := slices.Clone(builtins)
	for _, v := range custom {
		if !slices.ContainsFunc(out, func(t api.DiagnosticTarget) bool { return strings.EqualFold(t.Name, v.Name) }) {
			out = append(out, v)
		}
	}
	return out
}

var regions = map[string]*regexp.Regexp{
	"YouTube Premium": regexp.MustCompile("(?i)\"(?:INNERTUBE_CONTEXT_GL|countryCode)\"\\s*:\\s*\"([A-Z]{2})\""),
	"Prime Video":     regexp.MustCompile("(?i)\"currentTerritory\"\\s*:\\s*\"([A-Z]{2})\""),
	"TikTok":          regexp.MustCompile("(?i)\"region\"\\s*:\\s*\"([A-Z]{2})\""),
	"Max":             regexp.MustCompile("(?i)countryCode=([A-Z]{2})\\b"),
	"BBC iPlayer":     regexp.MustCompile("(?i)\"X-Country\"\\s*:\\s*\"([A-Z]{2})\""),
	"DAZN":            regexp.MustCompile("(?i)\"GeolocatedCountry\"\\s*:\\s*\"([A-Z]{2})\""),
	"Crunchyroll":     regexp.MustCompile("(?i)'code'\\s*:\\s*'([A-Z]{2})'"),
}
var restrictedPrime = regexp.MustCompile("(?i)\"isServiceRestricted\"\\s*:\\s*true")

func mediaResult(r *client.Result, body, location string) {
	s := strings.ToLower(body)
	location = strings.ToLower(location)
	if re := regions[r.Service]; re != nil {
		if m := re.FindStringSubmatch(body); len(m) > 1 {
			r.Region = strings.ToUpper(m[1])
		}
	}
	contains := func(keys ...string) bool {
		for _, k := range keys {
			if strings.Contains(s, k) {
				return true
			}
		}
		return false
	}
	switch {
	case contains("cf-chl-", "just a moment", "challenge-platform"):
		r.Status = "verification"
		r.Detail = "需要浏览器验证"
	case contains("not available in your region", "not available in your country", "unsupported_country") || strings.Contains(location, "geo-availability") || strings.Contains(location, "unavailable") || r.HTTP == 451 || r.HTTP == 403 ||
		r.Service == "YouTube Premium" && contains("www.google.cn") || r.Service == "TikTok" && contains("tiktok.com/hk/notfound") || r.Service == "Prime Video" && restrictedPrime.MatchString(s):
		r.Status = "restricted"
		r.Detail = "访问受限"
	case r.Service == "Netflix" && (r.HTTP == 404 || contains("oh no!")):
		r.Status = "originalsOnly"
		r.Detail = "可能仅限自制内容"
	case r.HTTP >= 500 || r.HTTP == 0:
		r.Status = "unreachable"
	case r.HTTP < 200 || r.HTTP >= 300 || r.Service == "YouTube Premium" && !contains("premiumpurchasebutton", "managesubscriptionbutton", "ad-free", "/month") ||
		r.Service == "Prime Video" && !contains("currentterritory") || r.Service == "TikTok" && r.Region == "" || (r.Service == "Grok" || r.Service == "Google AI Studio") && !contains(strings.ToLower(r.Service)):
		r.Status = "uncertain"
		r.Detail = "结果不确定"
	default:
		r.Status = "ok"
		r.Detail = "可访问"
	}
}

// Only built-in services may request a second, fixed regional signal.
// Information from a different FCP line must not be merged into a result.
func regionalTargets(service string) []string {
	switch service {
	case "ChatGPT":
		return []string{"https://chatgpt.com/cdn-cgi/trace"}
	case "Claude":
		return []string{"https://claude.ai/cdn-cgi/trace"}
	case "Grok":
		return []string{"https://grok.com/cdn-cgi/trace"}
	case "Crunchyroll":
		return []string{"https://www.crunchyroll.com/cdn-cgi/trace", "https://c.evidon.com/geo/country.js"}
	case "BBC iPlayer":
		return []string{"https://www.bbc.co.uk/userinfo"}
	case "DAZN":
		return []string{daznStartup}
	}
	return nil
}

const daznStartup = "https://startup.core.indazn.com/misl/v5/Startup"

func regionalSignal(t webTarget, body string) string {
	if strings.HasSuffix(t.address, "/cdn-cgi/trace") {
		return traceRegion(body)
	}
	if re := regions[t.label]; re != nil {
		if parts := re.FindStringSubmatch(body); len(parts) == 2 {
			return strings.ToUpper(parts[1])
		}
	}
	return ""
}
func applyRegion(row *client.Result, probe client.Result) bool {
	if row.Line == "" || row.Line != probe.Line || probe.Status != "ok" || !regionCode.MatchString(probe.Region) {
		return false
	}
	row.Region = probe.Region
	return true
}
