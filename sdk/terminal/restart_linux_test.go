//go:build !android

package terminal

import (
	"context"
	"net"
	"os"
	"testing"
	"time"
)

// tools/test-update-tun.sh runs this in an isolated Linux network namespace
// with no non-loopback interface and an ephemeral control plane.
func TestIsolatedAdapterRestart(t *testing.T) {
	if os.Getenv("FCP_ISOLATED_TUN") != "1" {
		t.Skip("requires the isolated TUN lab")
	}
	links, err := net.Interfaces()
	if err != nil || len(links) != 1 || links[0].Name != "lo" {
		t.Fatal("requires empty network namespace")
	}
	var index int
	var count int
	exerciseDesktopRestart(t, "adapter", func(m *Engine) {
		iface, err := net.InterfaceByName("fastcat0")
		if err != nil || iface.Index == index || iface.Flags&net.FlagUp == 0 || m.adapter == nil || !m.adapter.Live() || m.proxy != nil {
			t.Fatal("adapter was not freshly created", err)
		}
		index = iface.Index
		r := net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, "100.69.0.2:53")
		}}
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		for _, family := range []string{"ip4", "ip6"} {
			ips, e := r.LookupIP(ctx, family, "test.fastcat.invalid.")
			if e != nil || len(ips) != 1 {
				t.Fatalf("%s DNS after restart: %v", family, e)
			}
		}
		count++
	})
	if _, err = net.InterfaceByName("fastcat0"); err == nil || count != 3 {
		t.Fatal("expected three independent adapter sessions with clean shutdown")
	}
}
