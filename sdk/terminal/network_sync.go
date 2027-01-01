package terminal

import (
	"context"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/client"
)

// Shared by the six native hosts. Only a redacted display list is cached,
// in memory, and only for the currently authenticated engine.
type networkCache struct {
	routing *api.ClientRouting
	view    api.Network
	base    string
	checked time.Time
}

const networkInterval = client.NetworkInterval

func (m *Engine) rememberNetwork(n api.Network, full bool) {
	if n.Version == "" || n.Lines == nil {
		return
	}
	if full && m.active != nil {
		m.active.ObserveNetwork(n)
	}
	// The overview does not contain physical endpoints. A differing
	// active version bypasses the display cache in checkNetwork.
	cache := displayNetwork(n)
	var hints *api.ClientRouting
	if n.Routing != nil {
		hints = &api.ClientRouting{Default: n.Routing.Default, DisableCustom: n.Routing.DisableCustom}
	} else if m.networkCache.base == m.c.Base && m.networkCache.view.Version == n.Version {
		hints = m.networkCache.routing
	}
	m.networkCache = networkCache{routing: hints, view: cache, base: m.c.Base, checked: time.Now()}
	m.sess.reconcile(cache)
}

func displayNetwork(n api.Network) api.Network {
	return n.Redacted()
}

func (m *Engine) checkNetwork(ctx context.Context, force bool) error {
	cache := &m.networkCache
	if m.active != nil {
		// The active tunnel owns this cache, including its ETag. An overview
		// may be newer than the last full snapshot but omits the endpoints.
		if cache.base == m.c.Base && cache.view.Version != m.active.Version() {
			_, newer := m.active.DisplaySince(m.c.Base, cache.checked)
			force = force || newer.IsZero()
		}
		if err := m.active.PollNetwork(ctx, force); err != nil {
			return err
		}
		if view, at := m.active.DisplaySince(m.c.Base, time.Time{}); view.Version != "" {
			if cache.base != m.c.Base || view.Version != cache.view.Version {
				m.sess.reconcile(view)
			}
			*cache = networkCache{view: view, base: m.c.Base, checked: at}
			return nil
		}
	}
	previous := cache.view.Version
	if cache.base != m.c.Base {
		previous = ""
	}
	if !force && previous != "" && time.Since(cache.checked) < networkInterval {
		return nil
	}
	short, stop := context.WithTimeout(ctx, 4*time.Second)
	defer stop()
	n, changed, err := m.c.NetworkIfChanged(short, previous)
	if err != nil {
		return err
	}
	if changed {
		m.rememberNetwork(n, true)
	} else {
		cache.checked = time.Now()
	}
	return nil
}

func (m *Engine) syncNetwork(ctx context.Context, version string, force bool, visibleLine, visibleGroup string) (any, error) {
	if err := m.checkNetwork(ctx, force); err != nil {
		return nil, err
	}
	view := m.networkCache.view
	// The selection can change without a new ETag. Repeat the hint until
	// the host displays the new choice, never overwrite a later user edit.
	if (visibleLine != "" || visibleGroup != "") && visibleLine == m.assistResetLine && visibleGroup == m.assistResetGroup &&
		m.sess.PreferredLine == "" && m.sess.PreferredGroup == "" && view.Version != "" {
		return map[string]any{"changed": true, "reset_selection": true, "network": publicNetwork(view)}, nil
	}
	if version == view.Version {
		return map[string]any{"changed": false}, nil
	}
	return map[string]any{"changed": true, "network": publicNetwork(view)}, nil
}
