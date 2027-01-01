package control_test

import (
	"testing"
	"time"

	"fastcat.local/platform/api"
)

func TestNoticeSoundDefaultsAndSilentDelivery(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	c := f.device(t)
	_, err := c.Login(ctx, mail, pass, "sound")
	must(t, err)
	root := "/v1/account/notifications"
	now := time.Now().Unix()
	type M = map[string]any
	type result struct {
		Sound                struct{ Cursor, Message, Support int64 }
		Unread               int
		Alerts, SilentAlerts []int64
	}
	poll := func() result {
		t.Helper()
		var out result
		must(t, c.Do(ctx, "POST", root+"/sync", M{"local": true, "platform": "android"}, &out))
		return out
	}
	send := func(key string) {
		noticeExec(t, f, "SELECT notify_enqueue('system.test',$1,id,'{}',$2) FROM accounts WHERE email=$3", key, now, mail)
		noticeDrain(t, f, now)
	}
	first := poll()
	send("first")
	on := poll()
	expect(t, on.Sound.Message > first.Sound.Cursor && on.Sound.Message == on.Sound.Cursor, "default sound not on %+v", on)
	save := func(rev int, p M) {
		p["language"] = "zh"
		must(t, c.Do(ctx, "POST", root+"/preferences", M{"preferences": p, "revision": rev}, nil))
	}
	save(0, M{"messageSound": false, "supportSound": true})
	save(1, M{})
	send("quiet")
	off := poll()
	expect(t, off.Sound.Message == 0 && off.Sound.Cursor > on.Sound.Cursor && off.Unread > on.Unread, "muting should preserve unread %+v", off)
	noticeExec(t, f, `INSERT INTO notification_rules VALUES('system.test',1,'{"enabled":true,"channels":["inbox","push"],"mode":"parallel"}',0)`)
	send("silent")
	silent := poll()
	expect(t, len(silent.Alerts) == 1 && len(silent.SilentAlerts) == 1 && silent.Alerts[0] == silent.SilentAlerts[0] && silent.Sound.Message == 0, "muting should preserve delivery %+v", silent)
	save(2, M{"messageSound": true, "supportSound": false})
	send("audible")
	audible := poll()
	expect(t, len(audible.Alerts) == 1 && len(audible.SilentAlerts) == 0 && audible.Sound.Message <= silent.Sound.Cursor, "repeated local signal %+v", audible)
	again := poll()
	expect(t, len(again.Alerts) == 0 && again.Sound.Cursor == audible.Sound.Cursor, "duplicate %+v", again)
}

func TestNoticeSupportSoundAndPresence(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	member := f.device(t)
	_, err := member.Login(ctx, mail, pass, "sound")
	must(t, err)
	desk, _ := f.staffAccount(t, "sounddesk", "support")
	type M = map[string]any
	var th api.Thread
	must(t, desk.Do(ctx, "POST", "/v1/admin/support/duty", M{"mode": "on", "capacity": 2}, nil))
	must(t, member.Do(ctx, "POST", "/v1/support/open", nil, &th))
	must(t, member.Do(ctx, "POST", "/v1/support/send", api.ChatPost{Thread: th.ID, Key: "handoff", Text: "转人工"}, nil))
	must(t, desk.Do(ctx, "POST", "/v1/admin/support/"+th.ID+"/claim", nil, nil))
	must(t, desk.Do(ctx, "POST", "/v1/admin/support/send", api.ChatPost{Thread: th.ID, Key: "hello", Text: "hello"}, nil))
	noticeDrain(t, f, time.Now().Unix())
	type sound struct {
		Cursor, Support int64
		Thread          string
	}
	root := "/v1/account/notifications"
	sync := func() sound {
		t.Helper()
		var result struct{ Sound sound }
		must(t, member.Do(ctx, "POST", root+"/sync", M{"platform": "ios"}, &result))
		return result.Sound
	}
	s := sync()
	expect(t, s.Support > 0 && s.Thread == th.ID, "new reply not eligible %+v", s)
	must(t, member.Do(ctx, "POST", root+"/preferences", M{"revision": 0, "preferences": M{"language": "zh", "messageSound": true, "supportSound": false}}, nil))
	quiet := sync()
	expect(t, quiet.Support == 0 && quiet.Cursor == s.Cursor, "muting changed the message %+v", quiet)
	must(t, member.Do(ctx, "POST", root+"/preferences", M{"revision": 1, "preferences": M{"language": "zh", "messageSound": false, "supportSound": true}}, nil))
	expect(t, sync().Support == s.Support, "message mute affected chat")
	must(t, member.Do(ctx, "POST", "/v1/support/presence", M{"thread": th.ID, "visible": true}, nil))
	expect(t, sync().Support == 0, "active chat should be silent")
}
