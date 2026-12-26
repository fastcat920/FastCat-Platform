package control_test

import (
	"context"
	"fastcat.local/platform/sdk/client"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func annDevice(t *testing.T, f *fixture, platform string) client.Client {
	t.Helper()
	c := f.device(t)
	c.Platform = platform
	_, err := c.Login(t.Context(), mail, pass, platform)
	must(t, err)
	must(t, c.Do(t.Context(), "POST", annInbox+"/sync", annMap{"platform": platform, "local": true}, nil))
	return c
}
func shown(a annMap) annMap {
	return annMap{"id": a["id"], "revision": a["revision"], "round": a["round"]}
}
func TestAnnouncementDevices(t *testing.T) {
	f := newFixture(t, time.Hour)
	ctx := t.Context()
	phone := annDevice(t, f, "android")
	laptop := annDevice(t, f, "windows")
	web := annWeb(t, f)
	now := time.Now().Unix()
	noticeExec(t, f, "UPDATE announcement_devices SET last_seen=$1 WHERE platform='windows'", now+1)
	guard := `SELECT count(*) FROM notification_deliveries j JOIN notification_messages m ON m.id=j.message_id JOIN announcement_devices a ON a.endpoint=j.endpoint WHERE m.resource=$1 AND m.recipient=(SELECT id FROM accounts WHERE email=$2) AND j.channel='push'`
	send := func(id, mode string) annMap {
		a := initialAnn(id)
		a["policy"].(annMap)["device"] = mode
		b := saveAnn(t, f, a, "publish")
		issue(t, f, now+2)
		return b
	}
	smart := send("smart", "")
	noticeCount(t, f, guard, 1, "smart", mail)
	noticeCount(t, f, guard+" AND a.platform='windows'", 1, "smart", mail)
	must(t, web.Do(ctx, "POST", annAccount+"/view", shown(smart), nil))
	send("phone", "mobile")
	noticeCount(t, f, guard+" AND a.platform='android'", 1, "phone", mail)
	send("all", "all")
	noticeCount(t, f, guard, 2, "all", mail)
	send("quiet", "inbox")
	noticeCount(t, f, guard, 0, "quiet", mail)
	noticeDrain(t, f, now+150)
	noticeCount(t, f, guard+" AND j.code='SHOWN'", 1, "smart", mail)
	urgent := initialAnn("urgent")
	urgent["policy"].(annMap)["level"] = "urgent"
	b := saveAnn(t, f, urgent, "publish")
	issue(t, f, now+2)
	noticeCount(t, f, guard, 2, "urgent", mail)
	var count atomic.Int64
	var wg sync.WaitGroup
	for _, c := range []client.Client{phone, laptop, web, phone, laptop} {
		wg.Go(func() {
			var response struct{ Prompt bool }
			if err := c.Do(ctx, "POST", annAccount+"/view", shown(b), &response); err != nil {
				t.Error(err)
				return
			}
			if response.Prompt {
				count.Add(1)
			}
		})
	}
	wg.Wait()
	expect(t, count.Load() == 1, "claim count %d", count.Load())
	noticeCount(t, f, "SELECT count(*) FROM announcement_receipts WHERE article='urgent' AND shown>0 AND prompted>0 AND read_at=0", 1)
}
func TestAnnouncementFallback(t *testing.T) {
	f := newFixture(t, time.Hour)
	ctx := t.Context()
	m := &noticeMailer{}
	f.svc.Mailer = m
	web := annWeb(t, f)
	now := time.Now().Unix()
	test := func(key string, read bool) {
		a := initialAnn(key)
		p := a["policy"].(annMap)
		p["channels"] = []string{"push", "mail"}
		p["wait"] = 300
		saved := saveAnn(t, f, a, "publish")
		issue(t, f, now+1)
		if read {
			ack := shown(saved)
			ack["read"] = true
			must(t, web.Do(ctx, "POST", annAccount+"/receipt", ack, nil))
		}
	}
	test("read-notice", true)
	test("remind", false)
	query := `SELECT count(*) FROM notification_deliveries d JOIN notification_messages m ON d.message_id=m.id WHERE m.resource=$1 AND m.recipient=(SELECT id FROM accounts WHERE email=$2) AND d.channel='mail' AND `
	noticeDrain(t, f, now+299)
	noticeCount(t, f, query+"d.state='queued'", 1, "remind", mail)
	noticeDrain(t, f, now+310)
	noticeCount(t, f, query+"d.state='accepted'", 1, "remind", mail)
	noticeCount(t, f, query+"d.code='READ'", 1, "read-notice", mail)
	noticeDrain(t, f, now+600)
	noticeCount(t, f, query+"d.attempts=1", 1, "remind", mail)
	minute := (now / 60) % 1440
	p := annMap{"quietStart": (minute + 1439) % 1440, "quietEnd": (minute + 90) % 1440, "offset": 0, "language": "zh"}
	must(t, web.Do(ctx, "POST", annInbox+"/preferences", annMap{"preferences": p, "revision": 0}, nil))
	urgent := initialAnn("dnd")
	urgent["policy"].(annMap)["level"] = "urgent"
	b := saveAnn(t, f, urgent, "publish")
	issue(t, f, now+2)
	var response struct {
		Prompt bool
		Retry  int64
	}
	must(t, web.Do(ctx, "POST", annAccount+"/view", shown(b), &response))
	expect(t, !response.Prompt && response.Retry > now, "quiet prompt")
	noticeCount(t, f, query+"d.state='queued' AND d.due>$3", 1, "dnd", mail, now+5300)
	saveAnn(t, f, b, "hide")
	noticeCount(t, f, query+"d.code='WITHDRAWN'", 1, "dnd", mail)
}
func TestAnnouncementCampaignConsent(t *testing.T) {
	f := newFixture(t, time.Hour)
	web := annWeb(t, f)
	now := time.Now().Unix()
	send := func(id string) {
		a := initialAnn(id)
		a["policy"] = annMap{"member": true, "level": "marketing", "channels": []string{"mail"}}
		saveAnn(t, f, a, "publish")
		issue(t, f, now+1)
	}
	f.svc.Mailer = &noticeMailer{}
	send("no-consent")
	query := `SELECT count(*) FROM notification_deliveries d JOIN notification_messages m ON d.message_id=m.id WHERE m.ann_round IS NOT NULL AND m.recipient=(SELECT id FROM accounts WHERE email=$1) AND d.channel='mail'`
	noticeCount(t, f, query, 0, mail)
	post := func(ctx context.Context, rev int, p annMap) {
		must(t, web.Do(ctx, "POST", annInbox+"/preferences", annMap{"preferences": p, "revision": rev}, nil))
	}
	post(t.Context(), 0, annMap{"language": "zh", "announcementMarketing": true})
	post(t.Context(), 1, annMap{"language": "zh"})
	send("campaign1")
	send("campaign2")
	noticeCount(t, f, query+" AND d.state='accepted'", 1, mail)
}
