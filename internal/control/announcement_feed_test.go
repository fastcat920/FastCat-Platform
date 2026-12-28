package control_test

import (
	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/client"
	"testing"
	"time"
)

func annWeb(t *testing.T, f *fixture) client.Client {
	t.Helper()
	c := f.device(t)
	pub, err := c.Key.PublicKey()
	must(t, err)
	var session api.Session
	must(t, c.Do(t.Context(), "POST", "/v1/auth/web", api.Login{Email: mail, Password: pass, Name: "web", Public: pub}, &session))
	c.Token = session.Token
	return c
}

const annAccount = "/v1/account/announcements"
const annPublic = "/v1/public/announcements"
const annInbox = "/v1/account/notifications"

func issue(t *testing.T, f *fixture, now int64) {
	t.Helper()
	for range 20 {
		ok, err := f.svc.IssueAnnouncement(t.Context(), now)
		must(t, err)
		if !ok {
			noticeDrain(t, f, now)
			return
		}
	}
	t.Fatal("publications did not drain")
}
func TestAnnouncementRelease(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t, time.Minute)
	c := annWeb(t, f)
	mobile := f.device(t)
	_, err := mobile.Login(ctx, mail, pass, "phone")
	must(t, err)
	var now = time.Now().Unix()
	check := func(c client.Client, path string, want int) {
		t.Helper()
		var list []annMap
		must(t, c.Do(ctx, "GET", path, nil, &list))
		expect(t, len(list) == want, "feed %s want %d got %d", path, want, len(list))
	}
	inbox := func(c client.Client, want int, read bool) int64 {
		t.Helper()
		var resp struct {
			Items []struct {
				ID, Read                     int64
				Resource, Destination, Title string
			}
		}
		must(t, c.Do(ctx, "GET", annInbox, nil, &resp))
		n := 0
		var key int64
		for _, r := range resp.Items {
			if r.Destination == "announcement" {
				key = r.ID
				n++
				expect(t, (r.Read > 0) == read, "read mismatch")
			}
		}
		expect(t, n == want, "wanted %d announcements got %d", want, n)
		return key
	}
	a := initialAnn("member")
	a["policy"] = annMap{"member": true, "level": "normal"}
	saved := saveAnn(t, f, a, "publish")
	check(c, annAccount, 1)
	check(mobile, annAccount, 0)
	check(c, annPublic, 0)
	check(c, annPublic+"/member", 0)
	check(mobile, annAccount+"/member", 0)
	receipt := annMap{"id": "member", "round": saved["round"], "revision": saved["revision"], "read": true}
	expect(t, mobile.Do(ctx, "POST", annAccount+"/receipt", receipt, nil) != nil, "device read member content")
	must(t, c.Do(ctx, "POST", annAccount+"/receipt", receipt, nil))
	issue(t, f, now+2)
	issue(t, f, now+2)
	inbox(mobile, 0, false)
	inbox(c, 1, true)
	saved["title"] = "变化"
	updated := saveAnn(t, f, saved, "publish")
	issue(t, f, now+2)
	inbox(c, 1, true)
	expect(t, c.Do(ctx, "POST", annAccount+"/receipt", receipt, nil) != nil, "stale article")
	noticeCount(t, f, "SELECT count(*) FROM notification_messages WHERE resource='member' AND ann_round=1 AND title='变化' AND recipient=(SELECT id FROM accounts WHERE email=$1)", 1, mail)
	republished := saveAnn(t, f, updated, "again")
	issue(t, f, now+3)
	id := inbox(c, 1, false)
	var feed struct {
		Items []struct{ Destination string }
	}
	must(t, c.Do(ctx, "POST", annInbox+"/list", annMap{"messagesOnly": true}, &feed))
	for _, item := range feed.Items {
		expect(t, item.Destination != "announcement", "announcement leaked into message tab")
	}
	inbox(c, 1, false)
	must(t, c.Do(ctx, "POST", annInbox+"/receipt", annMap{"ids": []int64{id}, "read": true}, nil))
	noticeCount(t, f, "SELECT count(*) FROM announcement_receipts WHERE article='member' AND read_at>0", 2)
	saveAnn(t, f, republished, "hide")
	check(c, annAccount, 0)
	inbox(c, 0, false)
	b := initialAnn("future")
	b["starts"] = now + 300
	b["ends"] = now + 400
	saveAnn(t, f, b, "publish")
	issue(t, f, now+200)
	check(c, annPublic, 0)
	noticeCount(t, f, "SELECT count(*) FROM notification_events WHERE ref='future/1'", 0)
	issue(t, f, now+330)
	noticeCount(t, f, "SELECT count(*) FROM notification_events WHERE ref='future/1' AND target=(SELECT id FROM accounts WHERE email=$1)", 1, mail)
	issue(t, f, now+500)
	noticeCount(t, f, "SELECT count(*) FROM notification_events WHERE ref='future/1' AND target=(SELECT id FROM accounts WHERE email=$1)", 1, mail)
	d := initialAnn("website")
	d["policy"] = annMap{"site": true, "level": "normal"}
	saveAnn(t, f, d, "publish")
	issue(t, f, now+3)
	check(c, annPublic, 1)
	check(c, annAccount, 0)
	noticeCount(t, f, "SELECT count(*) FROM notification_events WHERE ref='website/1'", 0)
}
