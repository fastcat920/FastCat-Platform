package downloads

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"fastcat.local/platform/sdk/remote"
)

type lookup func(*http.Request) (*http.Response, error)

func (f lookup) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestLookupRequiresReleasedApp(t *testing.T) {
	const mobile = `{"resultCount":1,"results":[{"trackId":76543,"kind":"software","version":"3.1.2","supportedDevices":["iPhone15"]}]}`
	for _, v := range []struct{ platform, reply, status string }{
		{"ios", mobile, "ok"},
		{"ios", strings.ReplaceAll(mobile, "76543", "76544"), "channel"},
		{"ios", strings.ReplaceAll(mobile, "3.1.2", "3.1.1"), "version"},
		{"tvos", mobile, "channel"},
		{"tvos", strings.ReplaceAll(mobile, "iPhone15", "AppleTV4"), "ok"},
		{"macos-store", mobile, "channel"},
		{"macos-store", strings.ReplaceAll(mobile, "software", "mac-software"), "ok"},
		{"ios", `{"results":[{}]}`, "channel"},
		{"ios", mobile + "{}", "channel"},
	} {
		r := remote.Release{Build: 1, Version: "3.1.2", Platform: v.platform, Rollout: 10000, Artifacts: []remote.Artifact{{Format: "appstore", Arch: "universal", URL: "https://apps.apple.com/hk/app/fastcat/id76543"}}}
		hits := 0
		tr := lookup(func(req *http.Request) (*http.Response, error) {
			hits++
			u := req.URL
			if u.Host != "itunes.apple.com" || u.Path != "/lookup" || u.Query().Get("id") != "76543" || u.Query().Get("country") != "HK" || (u.Query().Get("entity") == "macSoftware") != (v.platform == "macos-store") {
				t.Fatalf("untrusted lookup %v", u)
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(v.reply))}, nil
		})
		if got := Check(t.Context(), r, tr); got != v.status || hits != 1 {
			t.Fatalf("%s: got %s instead of %s", v.platform, got, v.status)
		}
		r.Artifacts[0].URL = "https://apps.apple.com/app/not-an-app"
		if Check(t.Context(), r, tr) != "channel" || hits != 1 {
			t.Fatal("guessed an app id")
		}
		r.Artifacts[0].Format = "testflight"
		if Check(t.Context(), r, tr) != "beta" || hits != 1 {
			t.Fatal("beta is not a store release")
		}
		r.Rollout = 9900
		if Check(t.Context(), r, tr) != "rollout" || hits != 1 {
			t.Fatal("partial release checked")
		}
	}
}

func TestOnlyPublicDownloads(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:443", "[::1]:443", "10.1.2.3:443", "[::ffff:192.168.1.1]:443", "169.254.169.254:443", "100.64.34.2:443", "[fc00::1]:443", "[64:ff9b::a00:1]:443", "[2002:7f00:1::1]:443", "0.0.0.0:443", "[ff02::1]:443", "[2001:db8::1]:443", "[2001:4860::1%en0]:443", "example.test:443"} {
		if publicTarget(addr) {
			t.Fatalf("accepted %s", addr)
		}
	}
	for _, addr := range []string{"142.250.1.2:443", "[2606:4700::1111]:443"} {
		if !publicTarget(addr) {
			t.Fatalf("rejected %s", addr)
		}
	}
	tr := Transport()
	defer tr.CloseIdleConnections()
	if tr.Proxy != nil {
		t.Fatal("must not inherit proxy")
	}
	if conn, e := tr.DialContext(context.Background(), "tcp", "127.0.0.1:443"); e == nil || !strings.Contains(e.Error(), "non-public download address") {
		if conn != nil {
			conn.Close()
		}
		t.Fatalf("local dial: %v", e)
	}
}
