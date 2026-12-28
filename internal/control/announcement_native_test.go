package control_test

import (
	"fastcat.local/platform/sdk/client"
	"testing"
	"time"
)

func TestAnnouncementNativeSync(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	c := annWeb(t, f)
	a := initialAnn("broadcast")
	a["policy"] = annMap{"level": "important", "app": true, "member": true}
	saved := saveAnn(t, f, a, "publish")
	sync := func(user client.Client, show bool) string {
		t.Helper()
		var out struct {
			AnnouncementVersion string
			Announcement        *struct {
				Title, ID, Body string
				Round           int64
			}
		}
		must(t, user.Do(ctx, "POST", annInbox+"/sync", annMap{"platform": user.Platform, "local": false}, &out))
		expect(t, out.AnnouncementVersion != "" && (out.Announcement != nil) == show, "banner on %s", user.Platform)
		if show {
			expect(t, out.Announcement.ID == "broadcast" && out.Announcement.Body == "" && out.Announcement.Title == saved["title"], "headline")
		}
		return out.AnnouncementVersion
	}
	var v string
	for _, os := range []string{"android", "ios", "macos", "tvos", "windows", "linux"} {
		// One enrolled device at a time to exercise the normal plan limit.
		d := f.device(t)
		d.Platform = os
		_, err := d.Login(ctx, mail, pass, "lab")
		must(t, err)
		v = sync(d, true)
		var list []annMap
		must(t, d.Do(ctx, "GET", annAccount+"/broadcast", nil, &list))
		expect(t, len(list) == 1 && list[0]["body"] == saved["body"], "signed details")
		saved["title"] = os + " 新标题"
		saved = saveAnn(t, f, saved, "publish")
		expect(t, v != sync(d, true), "stale revision")
		must(t, d.Do(ctx, "POST", annAccount+"/receipt", annMap{"id": "broadcast", "round": saved["round"], "revision": saved["revision"], "read": true}, nil))
		sync(d, false)
		must(t, c.Do(ctx, "GET", annAccount, nil, &list))
		expect(t, len(list) == 1 && list[0]["read"].(float64) > 0, "shared read")
		saved = saveAnn(t, f, saved, "again")
		sync(d, true)
		noticeExec(t, f, "UPDATE devices SET revoked=true WHERE platform=$1", os)
	}
}

func TestAnnouncementBannerPlacement(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	c := annWeb(t, f)
	d := f.device(t)
	d.Platform = "ios"
	_, err := d.Login(ctx, mail, pass, "lab")
	must(t, err)
	publish := func(level string, pinned bool) annMap {
		a := initialAnn(level)
		a["policy"] = annMap{"level": level, "app": true, "member": true}
		a["pinned"] = pinned
		return saveAnn(t, f, a, "publish")
	}
	check := func(home, store string) string {
		t.Helper()
		var out struct {
			AnnouncementVersion             string
			Announcement, StoreAnnouncement struct{ ID string }
		}
		must(t, d.Do(ctx, "POST", annInbox+"/sync", annMap{"platform": d.Platform, "local": false}, &out))
		expect(t, out.Announcement.ID == home && out.StoreAnnouncement.ID == store, "unexpected headlines: %+v", out)
		return out.AnnouncementVersion
	}
	publish("normal", true)
	publish("marketing", true)
	check("", "marketing")
	publish("maintenance", true)
	check("maintenance", "marketing")
	publish("important", false)
	check("important", "marketing")
	a := publish("urgent", false)
	stamp := check("urgent", "marketing")
	receipt := annMap{"id": "urgent", "round": a["round"], "revision": a["revision"], "dismiss": true}
	must(t, c.Do(ctx, "POST", annAccount+"/receipt", receipt, nil))
	expect(t, check("important", "marketing") != stamp, "dismissal did not update sync stamp")
	var rows []annMap
	must(t, c.Do(ctx, "GET", annAccount+"/urgent", nil, &rows))
	expect(t, len(rows) == 1 && rows[0]["dismissed"] == true && rows[0]["read"] == float64(0), "dismissed article must remain unread")
	saveAnn(t, f, a, "again")
	check("urgent", "marketing")
	expect(t, c.Do(ctx, "POST", annAccount+"/receipt", receipt, nil) != nil, "old dismissal applied to new round")
}
