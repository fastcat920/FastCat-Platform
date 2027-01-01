package main

import (
	"reflect"
	"strings"
	"time"
)

// The worker publishes display-only rows for the visible tabs. No session,
// form values or SDK reference crosses into the native event loop.
type rootPages struct {
	views     map[string]page
	refreshAt time.Time
}

func (a *app) allowedRoot(id string) bool {
	if !a.status.Logged {
		return false
	}
	switch id {
	case "home", "profile":
		return true
	case "store":
		return !a.status.Remote.HideStore
	case "invite":
		return !a.status.Remote.HideInvite
	}
	return false
}

func (a *app) rootPage(id string) page {
	a.page = id
	switch id {
	case "profile":
		return a.profile()
	case "store":
		return a.store()
	case "invite":
		return a.invites()
	default:
		p, _ := a.home()
		return p
	}
}

// Home presentation may advance its carousel or clock. Rendering a
// hidden page must not start either timer on the live account.
func (a *app) rootModel() *app {
	return &app{homeSamples: a.homeSamples, status: a.status, overview: a.overview, alerts: a.alerts, unread: a.unread,
		connectedAt: a.connectedAt, restoreAt: a.restoreAt, selected: a.selected, group: a.group,
		adapter: a.adapter, fullTunnel: a.fullTunnel, lab: a.lab}
}

func (a *app) prepareRoots(p *page) {
	if !p.root || p.keep || p.err || p.section != a.page || !a.allowedRoot(a.page) ||
		len(p.tabs) == 0 || a.refreshAt.IsZero() {
		return
	}
	model := a.rootModel()
	roots := &rootPages{views: make(map[string]page, len(p.tabs)), refreshAt: a.refreshAt}
	for _, tab := range p.tabs {
		if a.allowedRoot(tab.id) {
			if tab.id == p.section {
				// A notice belongs to this rendering, not subsequent visits.
				view := *p
				view.notice, view.alert, view.alertID = "", false, 0
				view.roots = nil
				roots.views[tab.id] = view
			} else {
				roots.views[tab.id] = model.rootPage(tab.id)
			}
		}
	}
	p.roots = roots
}

// A route change while reading the store must refresh the cached home
// screen without replacing the store, its scroll position or an open form.
func (a *app) patchRoots(p *page, ids ...string) {
	if !p.keep || !a.allowedRoot(a.page) || a.refreshAt.IsZero() {
		return
	}
	model := a.rootModel()
	if p.roots == nil {
		p.roots = &rootPages{views: make(map[string]page, len(ids))}
	}
	for _, id := range ids {
		if a.allowedRoot(id) {
			p.roots.views[id] = model.rootPage(id)
		}
	}
}

// A keep result carries only changed views. A full result replaces the
// snapshot. Neither may reverse a newer click or revive a hidden tab.
func (w *window) resolveRoot(p page) page {
	if !w.passive || w.current.roots == nil || p.roots == nil {
		return p
	}
	id := w.current.section
	if p.keep {
		_, changed := p.roots.views[id]
		for key, view := range p.roots.views {
			if w.current.hasTab(key) {
				w.current.roots.views[key] = view
			}
		}
		if !changed {
			return p
		}
		p.roots = w.current.roots
	} else if id == p.section {
		return p
	}
	if next, ok := p.cachedRoot(id); ok {
		next.alert, next.alertID, next.notice = p.alert, p.alertID, p.notice
		return next
	}
	return p
}

func (p page) hasTab(id string) bool {
	for _, tab := range p.tabs {
		if tab.id == id {
			return true
		}
	}
	return false
}

func (p page) cachedRoot(id string) (page, bool) {
	if p.roots == nil {
		return page{}, false
	}
	next, ok := p.roots.views[id]
	if !ok {
		return page{}, false
	}
	next.roots, next.badges, next.theme, next.restoreAt = p.roots, p.badges, p.theme, p.restoreAt
	return next, true
}

// Called only for sidebar items. A button named "home" can also mean an
// explicit account reload, which must still reach the worker.
func (w *window) chooseRoot(id string) bool {
	if !w.current.hasTab(id) {
		return true
	}
	if w.pending && (!w.passive || w.queued != nil) {
		if w.queued == nil || strings.HasPrefix(w.queued.action, "@tab:") {
			w.queued = &event{action: "@tab:" + id}
		}
		return true
	}
	next, ok := w.current.cachedRoot(id)
	if !ok {
		return false
	}
	if id != w.current.section {
		w.show(next)
		w.tabCheck = time.Now().Add(250 * time.Millisecond)
	}
	return true
}

// Resolve a tab locally even when returning from a detail view. Network
// updates are scheduled separately by the window after taps settle.
func (a *app) enterTab(id string) (page, error) {
	if !a.allowedRoot(id) {
		return page{keep: true}, nil
	}
	if a.refreshAt.IsZero() {
		return a.open(id)
	}
	return a.rootPage(id), nil
}

func (a *app) refreshTab() (page, error) {
	if !a.allowedRoot(a.page) || time.Now().Before(a.refreshAt) {
		return page{keep: true}, nil
	}
	if err := a.refresh(); err != nil {
		if !a.status.Logged || a.core == nil || err == errVault {
			return page{}, err
		}
		a.refreshAt = time.Now().Add(3 * time.Second)
		return page{keep: true}, nil
	}
	return a.rootPage(a.page), nil
}

// Only defer passive list updates. Tab selection, authentication and changes
// to available tabs must take effect immediately, including during a fling.
func (w *window) rootScrolled() {
	if w != nil && w.current.root {
		w.scrollUntil = time.Now().Add(120 * time.Millisecond)
	}
}

func (w *window) refreshList(p page) bool {
	old := w.current
	if !old.root || !p.root || p.section != old.section || p.err || p.focus != "" ||
		p.title != old.title || p.theme != old.theme || len(p.rows) == 0 ||
		!reflect.DeepEqual(p.tabs, old.tabs) || !reflect.DeepEqual(p.shortcut, old.shortcut) ||
		!reflect.DeepEqual(p.support, old.support) {
		return false
	}
	switch p.section {
	case "invite", "store", "profile":
	default:
		return false
	}

	// Keep caches and badges current. While scrolling, copy actions must
	// continue to use the value actually shown in the old row.
	w.current = p
	w.current.loginPassword = ""
	w.pendingRows = nil
	if !reflect.DeepEqual(p.rows, old.rows) {
		w.pendingRows, w.current.rows = p.rows, old.rows
		if !time.Now().Before(w.scrollUntil) {
			w.displayRows()
			return true
		}
	}
	if old.badges != p.badges || old.notice != p.notice || p.notice != "" {
		w.ui.display(page{keep: true, badges: p.badges, notice: p.notice})
	}
	return true
}

func (w *window) displayRows() {
	w.current.rows, w.pendingRows = w.pendingRows, nil
	p := w.current
	p.preserveScroll = true
	w.ui.display(p)
}
