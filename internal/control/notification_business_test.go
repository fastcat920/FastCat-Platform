package control_test

import (
	"fastcat.local/platform/api"
	"sync"
	"testing"
	"time"
)

func TestNoticeBusinessAutomation(t *testing.T) {
	ctx := t.Context()
	x := sale(t)
	f := x.fixture
	now := time.Now().Unix()
	wrong := promotion()
	wrong.Scope.Kinds = []string{"renew"}
	x.savePromotion(wrong)
	must(t, f.svc.ScanNoticeOffers(ctx, now))
	noticeCount(t, f, "SELECT count(*) FROM marketing_events WHERE topic='promotion'", 0)
	noticeExec(t, f, "UPDATE notification_automation SET offers=true")
	must(t, f.svc.ScanNoticeOffers(ctx, now))
	noticeCount(t, f, "SELECT count(*) FROM marketing_events WHERE topic='promotion' AND account_id=(SELECT id FROM accounts WHERE email=$1)", 0, mail)
	live := promotion()
	live.Name = "selected"
	live.Priority = 9
	live = x.savePromotion(live)
	for range 2 {
		must(t, f.svc.ScanNoticeOffers(ctx, now))
	}
	inbox := x.snapshotMarketing().Marketing
	expect(t, len(inbox.Items) == 1, "offline offer not visible")
	noticeDrain(t, f, now+1)
	var mid int64
	must(t, f.db.QueryRow(ctx, "SELECT id FROM notification_messages WHERE reward_id=$1 AND title<>'' AND destination='store' AND read_at=0", inbox.Items[0].ID).Scan(&mid))
	must(t, x.user.Do(ctx, "POST", "/v1/account/notifications/receipt", map[string]any{"read": true, "ids": []int64{mid}}, nil))
	expect(t, x.snapshotMarketing().Marketing.Unread == 0, "receipt not shared")
	noticeExec(t, f, `INSERT INTO marketing_events(account_id,topic,reference,title,body,created)
 SELECT id,'gift','do-not-copy-gift-key','礼品卡已兑换','gift',$1 FROM accounts WHERE email=$2`, now, mail)
	noticeDrain(t, f, now+1)
	current := x.snapshotMarketing().Marketing
	expect(t, current.Unread == 1, "missing gift")
	must(t, x.user.Do(ctx, "POST", "/v1/marketing/read", api.MarketingRead{IDs: []int64{current.Items[0].ID}}, nil))
	noticeCount(t, f, "SELECT count(*) FROM notification_messages WHERE reward_id=$1 AND read_at=0", 0, current.Items[0].ID)
	noticeCount(t, f, "SELECT count(*) FROM notification_events WHERE ref LIKE '%do-not-copy%' OR fields::text LIKE '%do-not-copy%'", 0)
	// A delayed email may no longer match the user's current checkout.
	noticeExec(t, f, `INSERT INTO notification_rules VALUES('marketing.promotion',1,'{"enabled":true,"channels":["inbox","mail"],"mode":"unread","delay":600}',0)`)
	live.Enabled = false
	x.savePromotion(live)
	alt := promotion()
	alt.Name = "later"
	alt.Priority = 11
	alt = x.savePromotion(alt)
	must(t, f.svc.ScanNoticeOffers(ctx, now+2))
	for {
		ok, err := f.svc.ExpandOneNotice(ctx, now+3)
		must(t, err)
		if !ok {
			break
		}
	}
	alt.Enabled = false
	x.savePromotion(alt)
	noticeDrain(t, f, now+700)
	noticeCount(t, f, "SELECT count(*) FROM notification_deliveries d JOIN notification_messages m ON d.message_id=m.id WHERE d.channel='mail' AND d.code='STALE_EVENT' AND m.recipient=(SELECT id FROM accounts WHERE email=$1)", 1, mail)
}
func TestNoticeBusinessCoupons(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	now := time.Now().Unix()
	noticeExec(t, f, `UPDATE mail_channel SET enabled=true,settings='{"coupon":true}'`)
	issue := func(id string, until int64) {
		noticeExec(t, f, `INSERT INTO coupons(id,account_id,data,awarded_at) SELECT $1,id,jsonb_build_object('title','gift','until',$2::bigint,'from',$3::bigint),$3 FROM accounts WHERE email=$4`, id, until, now-100000, mail)
		noticeExec(t, f, `INSERT INTO marketing_events(account_id,topic,reference,title,body,created) SELECT id,'coupon',$1,'到账','gift',$2 FROM accounts WHERE email=$3`, id, now, mail)
	}
	issue("first", now+3000)
	noticeExec(t, f, `INSERT INTO notification_rules VALUES('marketing.coupon',1,'{"enabled":true,"channels":["inbox","mail"],"mode":"parallel"}',0)`)
	issue("next", now+9000)
	noticeCount(t, f, "SELECT count(*) FROM member_messages WHERE kind='coupon'", 1)
	noticeExec(t, f, "UPDATE notification_automation SET offers=true")
	noticeExec(t, f, "UPDATE coupons SET voided_at=$1 WHERE id='next'", now)
	for range 2 {
		must(t, f.svc.ScanNoticeOffers(ctx, now))
	}
	noticeCount(t, f, "SELECT count(*) FROM marketing_events WHERE topic='coupon_ending'", 1)
	noticeDrain(t, f, now+1)
	noticeCount(t, f, "SELECT count(*) FROM notification_deliveries WHERE code='ALREADY_QUEUED'", 1)
	noticeCount(t, f, "SELECT count(*) FROM notification_deliveries WHERE channel='mail' AND state IN ('queued','accepted')", 0)
}
func TestNoticeBusinessDaily(t *testing.T) {
	x := sale(t)
	f := x.fixture
	ctx := t.Context()
	var cfg struct {
		Settings struct {
			Daily    bool
			Revision int64
			Minute   int
		}
		Preview map[string]string
	}
	path := "/v1/admin/notifications/automation"
	must(t, f.admin.Do(ctx, "GET", path, nil, &cfg))
	expect(t, cfg.Settings.Minute == 540 && cfg.Settings.Daily && cfg.Preview["date"] != "", "defaults")
	expect(t, x.user.Do(ctx, "GET", path, nil, nil) != nil, "user got report")
	save := func(minute int) error {
		return f.admin.Do(ctx, "POST", path, map[string]any{"revision": 0, "minute": minute, "offset": 480, "daily": true, "largeAmount": 3000}, nil)
	}
	expect(t, save(1440) != nil, "invalid minute")
	must(t, save(540))
	expect(t, save(500) != nil, "stale revision")
	o := x.purchase("silver", 1, "notice-report-item")
	noticeCount(t, f, "SELECT count(*) FROM notification_events WHERE kind='business.payment'", 1)
	n := time.Now().In(time.FixedZone("lab", 28800))
	due := time.Date(n.Year(), n.Month(), n.Day()+1, 9, 0, 0, 0, n.Location()).Unix()
	noticeExec(t, f, "INSERT INTO refunds(reference,order_id,amount,created,state) VALUES('test-refund',$1,101,$2,'review')", o.ID, n.Unix())
	noticeExec(t, f, `INSERT INTO withdrawals(id,account_id,op_key,request_hash,amount,method,destination,status,created) SELECT 'x',id,'op','h',100,'manual','sensitive-location','requested',$1 FROM accounts WHERE email=$2`, n.Unix(), mail)
	noticeCount(t, f, "SELECT count(*) FROM notification_events WHERE kind IN ('business.refund','business.withdrawal') AND fields::text NOT LIKE '%sensitive-location%'", 2)
	must(t, f.svc.ScanNoticeDaily(ctx, due-1))
	noticeCount(t, f, "SELECT count(*) FROM notification_events WHERE kind='business.daily'", 0)
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if err := f.svc.ScanNoticeDaily(ctx, due); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	noticeCount(t, f, "SELECT count(*) FROM notification_events WHERE kind='business.daily' AND fields->>'date'=$1 AND fields->>'amount'='¥30.00' AND fields->>'payers'='1' AND fields->>'refunds'='¥1.01'", 1, n.Format("2006-01-02"))
	noticeCount(t, f, "SELECT count(*) FROM notification_events WHERE kind='business.daily'", 1)
}
