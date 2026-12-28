package terminal

import (
	"context"
	"errors"
	"fastcat.local/platform/api"
	"fastcat.local/platform/network/split"
	"fastcat.local/platform/sdk/client"
	"net"
	"testing"
	"time"
)

func TestRouteMode(t *testing.T) {
	m := &Engine{active: &client.Connection{}, policy: &liveTools{}}
	m.sess.Tools.Rules = []toolRule{{"127.0.0.1", true}}
	m.applyTools(m.sess.Tools)
	old := m.policy.dial.Load()
	l, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	for _, n := range []string{"tcp", "udp"} {
		c, e := m.policy.open(t.Context(), n, l.Addr().String())
		if e != nil {
			t.Fatal(e)
		}
		defer c.Close()
	}
	g := m.policy.direct
	if len(g.live) != 2 {
		t.Fatal("missing direct flows")
	}
	if _, e = m.changeTools([]byte(`{"action":"mode","mode":"global"}`)); e != nil {
		t.Fatal(e)
	}
	if !g.stopped || m.policy.direct != nil || len(g.live) > 0 {
		t.Fatal("direct flows retained")
	}
	if _, e = (*old)(t.Context(), "udp", l.Addr().String()); !errors.Is(e, net.ErrClosed) {
		t.Fatal(e)
	}
	if _, e = m.changeTools([]byte(`{"action":"mode","mode":"rule"}`)); e != nil {
		t.Fatal(e)
	}
	c, e := m.policy.open(t.Context(), "udp", l.Addr().String())
	if e != nil {
		t.Fatal(e)
	}
	c.Close()
	if len(m.policy.direct.live) != 0 {
		t.Fatal("leak")
	}
}

func TestModePrecedence(t *testing.T) {
	cfg := split.Config{Rules: []split.Rule{{Host: "vip.invalid", Direct: true}}}
	v := toolSettings{Mode: "rule", Rules: []toolRule{{"baidu.com", false}, {"example.org", true}}}
	d := v.matcher(cfg)
	if d("www.baidu.com") || !d("vip.invalid") || !d("example.org") || !d("qq.com") || d("unknown.com") {
		t.Fatal("rule precedence")
	}
	v.Mode = "global"
	d = v.matcher(cfg)
	if d("example.org") || d("vip.invalid") || d("qq.com") || d("192.168.0.1") {
		t.Fatal("global bypass")
	}
}

func TestRouteLiveVersion(t *testing.T) {
	m := &Engine{active: &client.Connection{}, policy: &liveTools{}}
	m.applyTools(m.sess.Tools)
	m.policy.update(&api.ClientRouting{Revision: 1, Default: "rule", Config: split.Config{Rules: []split.Rule{{Host: "127.0.0.1", Direct: true}}}})
	c, e := m.policy.open(t.Context(), "udp", "127.0.0.1:40831")
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	m.policy.update(&api.ClientRouting{Revision: 2, Default: "global"})
	if _, e = c.Write([]byte{1}); !errors.Is(e, net.ErrClosed) {
		t.Fatal("global did not close existing direct socket", e)
	}
	if _, e = m.changeTools([]byte(`{"action":"mode","mode":"rule"}`)); e != nil || m.policy.direct == nil {
		t.Fatal("device override", e)
	}
}

func TestTunnelModeSync(t *testing.T) {
	m := &Engine{active: &client.Connection{}, policy: &liveTools{}}
	m.sess.Session.Device = "one"
	m.applyTools(m.sess.Tools)
	old := m.policy.direct
	for _, bad := range []string{`{"device":"other","tools":{"mode":"global"}}`, `{"device":"one","tools":{"mode":"unknown"}}`} {
		if _, e := m.syncTools([]byte(bad)); e == nil || m.policy.direct != old {
			t.Fatal("accepted invalid app message")
		}
	}
	if _, e := m.syncTools([]byte(`{"device":"one","tools":{"mode":"global"}}`)); e != nil || !old.stopped || m.policy.effectiveMode(m.sess.Tools.Mode) != "global" {
		t.Fatal("live sync", e)
	}
	if _, e := m.syncTools([]byte(`{"device":"one","tools":{"mode":"rule"}}`)); e != nil || m.policy.direct == nil || m.policy.direct == old {
		t.Fatal("rollback", e)
	}
}

func TestDesktopTransportPrefs(t *testing.T) {
	for _, platform := range []string{"macos", "linux", "windows", "ios"} {
		m := &Engine{profiles: map[string]toolSettings{}}
		m.sess.Session.Device = "test"
		m.options.Target.Platform = platform
		for _, value := range []string{"tun", "system", "adapter", "proxy", "bad"} {
			old := m.sess.Tools.Transport
			_, err := m.changeTools([]byte(`{"action":"transport","transport":"` + value + `"}`))
			denied := platform == "ios" || value == "bad" || platform == "macos" && value == "adapter"
			if denied != (err != nil) || denied && old != m.sess.Tools.Transport || !denied && m.profiles[m.sess.toolKey()].Transport != value {
				t.Fatal(platform, value, err)
			}
		}
	}
}

func TestPendingDirectCancellation(t *testing.T) {
	// A blocked local lookup must not finish a direct connection after switch.
	started := make(chan struct{}, 2)
	d := &net.Dialer{Resolver: &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-ctx.Done()
		return nil, ctx.Err()
	}}}
	g := &directGroup{}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() { _, e := g.dial(ctx, d, "tcp", "pending.invalid.:443"); result <- e }()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("resolver not started")
	}
	g.stop()
	select {
	case e := <-result:
		if e == nil || ctx.Err() != nil {
			t.Fatal("lookup not cancelled", e)
		}
	case <-ctx.Done():
		t.Fatal("dangling dial")
	}
	if _, err := g.dial(ctx, d, "tcp", "pending.invalid.:443"); !errors.Is(err, net.ErrClosed) {
		t.Fatal("stale policy", err)
	}
}
