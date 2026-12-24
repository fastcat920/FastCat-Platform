package policy

import (
	"context"
	"crypto/tls"
	"fastcat.local/platform/network/transit"
	"net"
	"net/netip"
	"reflect"
	"strings"
	"time"
)

type Snapshot struct {
	Config  Config           `json:"config"`
	Proxies map[string]Proxy `json:"proxies"`
}

func (s Snapshot) Compile(ctx context.Context, dir string, links map[string]transit.DialTarget, local []netip.Prefix) (*Engine, error) {
	e, err := New(s.Config, links, local)
	if err != nil {
		return nil, err
	}
	for tag, p := range s.Proxies {
		if !p.Valid() || !strings.HasPrefix(tag, "proxy:") {
			return nil, ErrPolicy
		}
		e.outlets[tag] = p.Dial
	}
	check := func(a string) bool {
		return !strings.HasPrefix(a, "bundle:") && (!strings.HasPrefix(a, "proxy:") || e.outlets[a] != nil)
	}
	if !check(e.fallback) {
		return nil, ErrPolicy
	}
	sets := map[string]*geoSet{}
	for i, r := range e.rules {
		if !check(r.Action) {
			return nil, ErrPolicy
		}
		if r.geoKey != "" {
			if sets[r.geoKey] == nil {
				g, err := readSet(ctx, dir, r.geoKey)
				if err != nil {
					return nil, err
				}
				sets[r.geoKey] = g
			}
			e.rules[i].geo = sets[r.geoKey]
		}
	}
	e.pending = false
	return e, nil
}
func (e *Engine) Follow(ctx context.Context, dir string, links map[string]transit.DialTarget, local []netip.Prefix, fetch func(context.Context) (Snapshot, error)) error {
	var last Snapshot
	var updated time.Time
	refresh := func() error {
		sub, cancel := context.WithTimeout(ctx, 65*time.Second)
		defer cancel()
		data, err := fetch(sub)
		if err != nil {
			return err
		}
		if time.Since(updated) < 24*time.Hour && reflect.DeepEqual(data, last) {
			return nil
		}
		engine, err := data.Compile(sub, dir, links, local)
		if err != nil {
			return err
		}
		e.active.Store(engine)
		last = data
		updated = time.Now()
		return nil
	}
	if err := refresh(); err != nil {
		return err
	}
	go func() {
		t := time.NewTicker(30 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				_ = refresh()
			}
		}
	}()
	return nil
}
func (p Proxy) Probe(ctx context.Context) error {
	c, err := p.Dial(ctx, "tcp", "1.1.1.1:443")
	if err != nil {
		return err
	}
	defer c.Close()
	return verify(ctx, c)
}
func verify(ctx context.Context, c net.Conn) error {
	t := tls.Client(c, &tls.Config{ServerName: "one.one.one.one", MinVersion: tls.VersionTLS12})
	return t.HandshakeContext(ctx)
}
