package main

import (
	"testing"
	"time"
)

func tabFixture() (*app, *window, *routeTestUI) {
	a := &app{lab: true, refreshAt: time.Now().Add(time.Minute)}
	a.status.Logged = true
	p := a.rootPage("home")
	a.prepareRoots(&p)
	v := &routeTestUI{}
	w := &window{ui: v, current: p, in: make(chan event, 4), out: make(chan page, 1),
		focused: true, next: time.Now().Add(time.Hour), nextLines: time.Now().Add(time.Hour)}
	return a, w, v
}

func TestRootPatchWhileReadingAndWhileSwitching(t *testing.T) {
	for _, during := range []bool{false, true} {
		a, w, v := tabFixture()
		w.send("@tab:invite", nil)
		w.send("@networkSync", nil)
		a.page = (<-w.in).origin
		if during {
			w.send("@tab:home", nil)
		}
		before := v.replacements
		a.status.Connected, a.status.Name = true, "renamed node"
		a.alerts.storeBanner = desktopAnnouncement{ID: "updated", Title: "New"}
		update := page{keep: true, badges: badgeCounts{home: 4}}
		a.patchRoots(&update, "home")
		a.patchRoots(&update, "store")
		if a.page != "invite" || !a.connectedAt.IsZero() {
			t.Fatal("hidden root changed live navigation or timer")
		}
		w.out <- update
		w.tick()
		if !during {
			if v.replacements != before || w.current.section != "invite" {
				t.Fatal("unrelated root rebuilt during hidden route update")
			}
			w.send("@tab:home", nil)
		}
		has := func(id, value string) bool {
			for _, r := range w.current.rows {
				if r.id == id && r.value == value {
					return true
				}
			}
			return false
		}
		if w.current.section != "home" || !has("lines", "renamed node") || w.current.badges.home != 4 {
			t.Fatalf("home stale, switch during request=%v", during)
		}
		w.send("@tab:store", nil)
		if !has("noticeArticle:updated", "") || len(w.in) != 0 {
			t.Fatal("another patch or a tab was lost")
		}
		w.send("@tab:profile", nil)
		if w.current.section != "profile" || w.current.badges.home != 4 {
			t.Fatal("patch dropped other views or badges")
		}
	}
}

func TestRootSwitchIsLocalDuringSlowPoll(t *testing.T) {
	a, w, v := tabFixture()
	w.send("@tick", nil)
	poll := <-w.in
	for i := 0; i < 50; i++ {
		for _, id := range []string{"store", "profile", "home", "invite"} {
			w.send("@tab:"+id, map[string]string{"old": "discard"})
			if w.current.section != id || v.busy || w.queued != nil || len(w.in) != 0 {
				t.Fatalf("missed or blocked %s", id)
			}
		}
	}
	w.send("@tab:invite", nil)
	if v.replacements != 200 || poll.origin != "home" {
		t.Fatal("unexpected redraw")
	}
	a.overview.Wallet.Code = "updated"
	next := a.rootPage("home")
	a.prepareRoots(&next)
	w.out <- next
	if !w.tick() || w.current.section != "invite" || w.pending {
		t.Fatal("late response replaced selection")
	}
	found := false
	for _, row := range w.current.rows {
		if row.id == "copy:code" && row.detail == "updated" {
			found = true
		}
	}
	if !found {
		t.Fatal("selected page missed fresh data")
	}
	w.send("@tick", nil)
	e := <-w.in
	if e.origin != "invite" || len(e.fields) != 0 {
		t.Fatal("worker lost origin or got stale fields")
	}
	_, _ = a.handle(e)
	if a.page != "invite" {
		t.Fatal("worker disagrees with selected root")
	}
}

func TestRootSwitchRetainsNewestChoiceWithoutReplayingForm(t *testing.T) {
	a, w, _ := tabFixture()
	w.send("connect", nil)
	<-w.in
	for _, id := range []string{"store", "invite", "profile"} {
		w.send("@tab:"+id, map[string]string{"password": "unused"})
	}
	if w.queued == nil || w.queued.action != "@tab:profile" || len(w.queued.fields) != 0 {
		t.Fatal("lost last selection")
	}
	w.out <- page{keep: true}
	if !w.tick() || w.current.section != "profile" || w.queued != nil || len(w.in) != 0 {
		t.Fatal("did not apply final selection")
	}
	w.send("@networkSync", nil)
	<-w.in
	w.send("@tab:store", nil)
	a.status.Remote.HideStore = true
	p := a.rootPage("home")
	a.prepareRoots(&p)
	w.out <- p
	if !w.tick() || w.current.hasTab("store") || w.current.section != "home" {
		t.Fatal("server disabled tab still active")
	}
	w.send("@tab:store", nil)
	if len(w.in) != 0 || w.current.section != "home" {
		t.Fatal("hidden destination selected")
	}
	a.reset()
	if !a.refreshAt.IsZero() {
		t.Fatal("freshness leaked across accounts")
	}
	w.show(page{section: "login"})
	w.send("@tab:invite", nil)
	if w.current.roots != nil || w.current.section != "login" {
		t.Fatal("cache survived logout")
	}
}

func TestRootRefreshCoalescesWithoutBlockingOrHijackingExplicitRefresh(t *testing.T) {
	a, w, v := tabFixture()
	w.send("@tab:profile", nil)
	w.tabCheck = time.Now().Add(-time.Second)
	w.tick()
	if len(w.in) != 0 {
		t.Fatal("fresh overview reloaded")
	}
	w.current.roots.refreshAt = time.Now().Add(-time.Second)
	w.send("@tab:store", nil)
	w.send("@tab:home", nil)
	w.tabCheck = time.Now().Add(-time.Second)
	w.tick()
	if len(w.in) != 1 || (<-w.in).action != "@tabRefresh" || v.busy {
		t.Fatal("expected one background read")
	}
	w.send("@tab:profile", nil)
	if w.current.section != "profile" {
		t.Fatal("refresh blocked the UI")
	}
	w.out <- page{keep: true}
	w.tick()
	w.send("@tab:home", nil)
	w.send("home", nil)
	if len(w.in) != 1 || (<-w.in).action != "home" {
		t.Fatal("explicit refresh dropped")
	}
	p := a.frame("other")
	a.prepareRoots(&p)
	if p.roots != nil {
		t.Fatal("prompt mistaken for a root")
	}
}

type scrollTestUI struct {
	routeTestUI
	last page
}

func (v *scrollTestUI) display(p page) {
	v.last = p
	v.routeTestUI.display(p)
}

func TestRootScrollCoalescesChangesAndUpdatesBadges(t *testing.T) {
	for _, id := range []string{"invite", "store", "profile"} {
		t.Run(id, func(t *testing.T) {
			a, w, _ := tabFixture()
			v := &scrollTestUI{}
			w.ui = v
			w.send("@tab:"+id, nil)
			initial := len(w.current.rows)
			update := func(text string, count int) {
				w.send("@tabRefresh", nil)
				<-w.in
				p := a.rootPage(id)
				if text != "" {
					p.note(text)
				}
				p.badges = badgeCounts{home: count}
				a.prepareRoots(&p)
				w.out <- p
				w.tick()
				if w.current.roots != p.roots || w.current.badges.home != count || v.last.badges.home != count {
					t.Fatal("badges or cached roots stale")
				}
			}
			update("", 1)
			if !v.last.keep || v.replacements != 1 {
				t.Fatal("unchanged root rebuilt")
			}
			w.rootScrolled()
			update("earlier", 2)
			update("latest", 3)
			if v.replacements != 1 || len(w.current.rows) != initial || !v.last.keep {
				t.Fatal("replaced a moving list")
			}
			w.scrollUntil = time.Now().Add(-time.Second)
			w.tick()
			if !v.last.preserveScroll || len(w.current.rows) != initial+1 || w.current.rows[initial].text != "latest" || v.replacements != 2 {
				t.Fatal("lost last update or reset scroll position")
			}
			w.tick()
			if v.replacements != 2 || w.current.preserveScroll {
				t.Fatal("display hint persisted")
			}
			update("at rest", 4)
			if !v.last.preserveScroll || v.replacements != 3 {
				t.Fatal("idle update deferred or scroller replaced")
			}
		})
	}
}

func TestRootScrollRejectsStaleUpdates(t *testing.T) {
	a, w, v := tabFixture()
	w.send("@tab:invite", nil)
	w.rootScrolled()
	p := a.rootPage("invite")
	p.note("changed")
	a.prepareRoots(&p)
	if !w.refreshList(p) || w.pendingRows == nil {
		t.Fatal("expected a deferred list")
	}
	initial := a.rootPage("invite")
	a.prepareRoots(&initial)
	if !w.refreshList(initial) || w.pendingRows != nil {
		t.Fatal("reverted data still queued")
	}
	w.refreshList(p)
	w.send("@tab:profile", nil)
	w.tick()
	if w.pendingRows != nil || v.replacements != 2 || w.current.section != "profile" {
		t.Fatal("old list arrived after switching")
	}
	w.send("@tab:invite", nil)
	if w.current.rows[len(w.current.rows)-1].text != "changed" {
		t.Fatal("did not retain latest cache")
	}
	w.rootScrolled()
	w.refreshList(initial)
	w.send("@tick", nil)
	<-w.in
	a.status.Remote.HideInvite = true
	home := a.rootPage("home")
	a.prepareRoots(&home)
	w.out <- home
	w.tick()
	if w.pendingRows != nil || w.current.hasTab("invite") || w.current.section != "home" {
		t.Fatal("disabled tab retained")
	}
}

func TestRootScrollNeverDefersLogout(t *testing.T) {
	a, w, _ := tabFixture()
	w.send("@tab:store", nil)
	w.rootScrolled()
	p := a.rootPage("store")
	p.note("pending")
	w.refreshList(p)
	w.send("@tick", nil)
	<-w.in
	w.out <- page{section: "login"}
	w.tick()
	if w.pendingRows != nil || w.current.roots != nil || w.current.section != "login" {
		t.Fatal("account data survived logout")
	}
}
