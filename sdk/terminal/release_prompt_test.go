package terminal

import (
	"testing"
	"time"

	"fastcat.local/platform/sdk/remote"
)

func TestMobileReleaseReminders(t *testing.T) {
	for _, platform := range []string{"ios", "tvos", "macos-store", "android"} {
		t.Run(platform, func(t *testing.T) {
			opts := config{Target: remote.Host(platform, "1.0.0", 1), UpdateDir: t.TempDir()}
			if platform == "macos-store" {
				opts.Target = remote.Host("macos", "1.0.0", 1)
				opts.SystemTunnel = true
			}
			p := &remote.PromptPolicy{Title: "更新提醒", Mode: "recommended", ReminderHours: 6, Notify: true}
			release := remote.Release{Platform: platform, Version: "1.1.0", Build: 2, Rollout: 10000, Notes: "说明", Prompt: p, Artifacts: []remote.Artifact{{Arch: "universal"}}}
			catalog := &remote.Catalog{Revision: 2, Managed: []string{platform}, Releases: []remote.Release{release}}
			start := func() *Engine {
				m := &Engine{options: opts, feed: &remote.Loader{Last: remote.Document{Revision: 1}}, signup: publicSignup{Catalog: catalog}}
				m.restoreNotice()
				return m
			}
			m := start()
			request := []byte(`{"build":2}`)
			ctx := t.Context()
			if m.remoteView()["remind"] != true || m.targetUpdate(m.feed.Last).Prompt != p {
				t.Fatal("mobile prompt not exposed")
			}
			if _, err := m.muteRelease(ctx, "updateIgnore", request); err == nil {
				t.Fatal("recommended release incorrectly ignored")
			}
			before := time.Now()
			if _, err := m.muteRelease(ctx, "updateLater", request); err != nil {
				t.Fatal(err)
			}
			if m.sess.MutedUntil < before.Add(6*time.Hour).Unix() || m.sess.MutedUntil > time.Now().Add(6*time.Hour).Unix() || m.remoteView()["remind"] != false {
				t.Fatal("wrong reminder interval")
			}
			m = start()
			if m.remoteView()["remind"] != false {
				t.Fatal("lost reminder on restart")
			}
			p.Ignore = true
			if _, err := m.muteRelease(ctx, "updateIgnore", request); err != nil {
				t.Fatal(err)
			}
			if start().sess.MutedUntil != 253402300799 {
				t.Fatal("ignore was not persisted")
			}
			catalog.Releases[0].RequiredBelow = 2
			if start().remoteView()["remind"] != true {
				t.Fatal("mandatory release suppressed")
			}
			for _, op := range []string{"updateLater", "updateIgnore"} {
				if _, err := m.muteRelease(ctx, op, request); err == nil {
					t.Fatal("muted mandatory release")
				}
			}
			catalog.Releases[0].RequiredBelow = 0
			catalog.Releases[0].Build = 3
			catalog.Releases[0].Prompt = nil
			if start().remoteView()["remind"] != true {
				t.Fatal("ignore leaked to next build")
			}
			if hours, ignore := m.targetUpdate(m.feed.Last).Reminder(); hours != 24 || !ignore {
				t.Fatal("legacy defaults changed")
			}
		})
	}
}
