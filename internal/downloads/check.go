// Package downloads verifies public distribution before links reach the web.
// Only signed, validated releases should be passed to Check.
package downloads

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"fastcat.local/platform/internal/staging"
	"fastcat.local/platform/sdk/remote"
)

// Filter the resolved destination on each actual dial, including IPv4-mapped
// addresses. No proxy, redirect or second unverified DNS lookup is permitted.
var reserved = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"), netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"), netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("2001:db8::/32"), netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("3fff::/20"),
}

func publicTarget(address string) bool {
	addr, err := netip.ParseAddrPort(address)
	if err != nil || addr.Addr().Zone() != "" {
		return false
	}
	a := addr.Addr().Unmap()
	if !a.IsGlobalUnicast() || a.IsPrivate() || a.Is6() && !netip.MustParsePrefix("2000::/3").Contains(a) {
		return false
	}
	for _, prefix := range reserved {
		if prefix.Contains(a) {
			return false
		}
	}
	return true
}

func Transport() *http.Transport {
	dial := net.Dialer{Timeout: 12 * time.Second, ControlContext: func(_ context.Context, _, address string, _ syscall.RawConn) error {
		if !publicTarget(address) {
			return errors.New("non-public download address")
		}
		return nil
	}}
	return &http.Transport{DialContext: dial.DialContext, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}, TLSHandshakeTimeout: 12 * time.Second, ResponseHeaderTimeout: 25 * time.Second, IdleConnTimeout: 45 * time.Second, DisableCompression: true}
}

// Check returns a stable, credential-free status for the publishing dashboard.
// A partially verified multi-architecture release must never become public.
func Check(ctx context.Context, r remote.Release, tr http.RoundTripper) string {
	if r.Rollout != 10000 {
		return "rollout"
	}
	if tr == nil {
		t := Transport()
		defer t.CloseIdleConnections()
		tr = t
	}
	if len(r.Artifacts) == 0 {
		return "invalid"
	}
	for _, a := range r.Artifacts {
		switch a.Format {
		case "testflight":
			return "beta"
		case "appstore":
			return store(ctx, r, a.URL, tr)
		default:
			err := staging.VerifyRemote(ctx, remote.Update{Build: r.Build, Version: r.Version, Artifact: a}, tr)
			if err != nil {
				var f staging.Failure
				if errors.As(err, &f) {
					if f.Status != 0 {
						return fmt.Sprintf("http-%d", f.Status)
					}
					return f.Reason
				}
				return "network"
			}
		}
	}
	return "ok"
}

var storePath = regexp.MustCompile(`^/(?:([a-zA-Z]{2})/)?app/(?:[^/]+/)?id([1-9][0-9]{0,18})/?$`)

func store(ctx context.Context, r remote.Release, link string, tr http.RoundTripper) string {
	u, e := url.Parse(link)
	if e != nil || u.Host != "apps.apple.com" || u.Scheme != "https" || u.RawPath != "" || u.User != nil {
		return "channel"
	}
	parts := storePath.FindStringSubmatch(u.Path)
	if parts == nil {
		return "channel"
	}
	region := strings.ToUpper(parts[1])
	if region == "" {
		region = "US"
	}
	entity := "software"
	if r.Platform == "macos-store" {
		entity = "macSoftware"
	}
	lookup := "https://itunes.apple.com/lookup?id=" + parts[2] + "&country=" + region + "&entity=" + entity
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, lookup, nil)
	c := http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, e := c.Do(req)
	if e != nil {
		return "network"
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Sprintf("http-%d", resp.StatusCode)
	}
	var catalog struct {
		ResultCount int
		Results     []struct {
			TrackID          int64
			Version, Kind    string
			SupportedDevices []string
		}
	}
	const limit = 1 << 20
	body, e := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if e != nil || len(body) > limit || json.Unmarshal(body, &catalog) != nil || catalog.ResultCount != 1 || len(catalog.Results) != 1 {
		return "channel"
	}
	app := catalog.Results[0]
	if strconv.FormatInt(app.TrackID, 10) != parts[2] {
		return "channel"
	}
	if app.Version != r.Version {
		return "version"
	}
	if r.Platform == "macos-store" && app.Kind == "mac-software" {
		return "ok"
	}
	if app.Kind == "software" {
		for _, device := range app.SupportedDevices {
			if r.Platform == "tvos" && strings.HasPrefix(device, "AppleTV") || r.Platform == "ios" && (strings.HasPrefix(device, "iPhone") || strings.HasPrefix(device, "iPad")) {
				return "ok"
			}
		}
	}
	return "channel"
}
