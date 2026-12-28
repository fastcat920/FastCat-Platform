package control_test

import (
	"fastcat.local/platform/api"
	"testing"
	"time"
)

type annStatsRow struct {
	Round, Issued, Targets, Pending, Received, Readers, TargetReaders, Opened, TargetOpens, MemberOpens, AppOpens, PageViews, Banners, Prompts int64
	Cancelled                                                                                                                                  bool
	Channels                                                                                                                                   []struct {
		Channel                                     string
		Total, Accepted, Waiting, Accounts, Skipped int
	}
	Reasons []struct {
		Code  string
		Total int
	}
}

func TestAnnouncementStats(t *testing.T) {
	f := newFixture(t, time.Hour)
	ctx := t.Context()
	c := annWeb(t, f)
	phone := annDevice(t, f, "android")
	_ = annDevice(t, f, "windows")
	path := annPath + "/counters/stats"
	stats := func(n int) []annStatsRow {
		t.Helper()
		var rows []annStatsRow
		must(t, f.admin.Do(ctx, "GET", path, nil, &rows))
		expect(t, len(rows) == n, "expected %d releases, got %d", n, len(rows))
		return rows
	}
	stats(0)
	now := time.Now().Unix()
	a := initialAnn("counters")
	a["policy"].(annMap)["level"] = "urgent"
	k := saveAnn(t, f, a, "publish")
	expect(t, c.Do(ctx, "GET", path, nil, nil) != nil, "ordinary member saw admin analytics")
	must(t, c.Do(ctx, "POST", annAccount+"/view", shown(k), nil))
	for range 2 {
		must(t, phone.Do(ctx, "POST", annPublic+"/view", shown(k), nil))
	}
	read := shown(k)
	read["read"] = true
	must(t, c.Do(ctx, "POST", annAccount+"/receipt", read, nil))
	must(t, phone.Do(ctx, "POST", annAccount+"/receipt", read, nil))
	first := stats(1)[0]
	expect(t, first.Banners == 1 && first.Prompts == 1 && first.Readers == 1 && first.TargetReaders == 0 && first.PageViews == 2 && first.MemberOpens == 1 && first.AppOpens == 0, "before fanout %+v", first)
	issue(t, f, now+2)
	first = stats(1)[0]
	expect(t, first.TargetReaders == 1 && first.TargetOpens == 1 && first.Issued > 0 && first.Targets >= 1 && first.Pending == 0, "issued %+v", first)
	second := saveAnn(t, f, k, "again")
	issue(t, f, now+4)
	must(t, c.Do(ctx, "POST", annPublic+"/view", shown(k), nil))
	rows := stats(2)
	expect(t, rows[1].Cancelled && rows[1].PageViews == 2 && rows[0].Round == 2 && rows[0].PageViews == 0 && rows[0].Readers == 0, "stale receipt counted %+v", rows)
	var id int64
	must(t, f.svc.DB.QueryRow(ctx, "SELECT id FROM notification_messages WHERE resource='counters' AND ann_round=2 AND recipient=(SELECT id FROM accounts WHERE email=$1)", mail).Scan(&id))
	// Simulate a lagging database clock on the legacy visibility path.
	noticeCount(t, f, `SELECT count(*) FROM notification_messages m JOIN announcement_list a ON a.id=m.resource WHERE m.id=$1 AND NOT ann_inbox(m.recipient,'',m.resource,m.ann_round,a.starts-1) AND ann_inbox(m.recipient,'',m.resource,m.ann_round,a.starts)`, 1, id)
	noticeExec(t, f, `CREATE OR REPLACE FUNCTION ann_inbox(uid text, dev text, item text, generation bigint) RETURNS boolean LANGUAGE sql STABLE AS $$ SELECT ann_inbox(uid,dev,item,generation,0::bigint) $$`)
	must(t, c.Do(ctx, "POST", annInbox+"/receipt", annMap{"ids": []int64{id}, "read": true}, nil))
	r := stats(2)[0]
	expect(t, r.Readers == 1 && r.TargetReaders == 1 && r.Opened == 0 && r.Received == 1, "bulk read is not a view %+v", r)
	push := false
	for _, ch := range r.Channels {
		if ch.Channel == "push" {
			push = ch.Total >= 2 && ch.Waiting == 0 && ch.Skipped == ch.Total
		}
		if ch.Channel == "inbox" {
			expect(t, ch.Accounts == ch.Accepted && ch.Total > 0, "inbox counters %+v", ch)
		}
	}
	expect(t, push, "push device counts %+v", r)
	viewed := shown(second)
	viewed["read"] = true
	must(t, phone.Do(ctx, "POST", annAccount+"/receipt", viewed, nil))
	saveAnn(t, f, second, "hide")
	must(t, c.Do(ctx, "POST", annPublic+"/view", shown(second), nil))
	r = stats(2)[0]
	expect(t, r.Opened == 1 && r.AppOpens == 1 && r.MemberOpens == 0 && r.PageViews == 0 && r.Cancelled && len(r.Reasons) > 0, "withdrawal should retain analytics %+v", r)
}
func TestAnnouncementStatsLegacy(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	c := annWeb(t, f)
	v := api.Article{ID: "legacy-stats", Title: "旧内容", Body: "旧版", Published: true, Kind: "notice", Audience: "web"}
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/content", v, nil))
	must(t, f.svc.Migrate(ctx))
	var items []annMap
	must(t, c.Do(ctx, "GET", annAccount, nil, &items))
	expect(t, len(items) == 1, "missing old content")
	body := shown(items[0])
	must(t, c.Do(ctx, "POST", annPublic+"/view", body, nil))
	body["read"] = true
	must(t, c.Do(ctx, "POST", annAccount+"/receipt", body, nil))
	must(t, f.svc.Migrate(ctx))
	issue(t, f, time.Now().Unix()+5)
	var rows []annStatsRow
	must(t, f.admin.Do(ctx, "GET", annPath+"/legacy-stats/stats", nil, &rows))
	expect(t, len(rows) == 1 && rows[0].PageViews == 1 && rows[0].Readers == 1 && rows[0].Round == 0 && rows[0].Targets == 0 && len(rows[0].Channels) == 0, "legacy stats %+v", rows)
}

func TestAnnouncementParallelRelease(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	now := time.Now().Unix()
	// Real PostgreSQL rows with no credentials capable of login, in the fixture schema only.
	noticeExec(t, f, `INSERT INTO accounts(id,email,secret,plan_id,expires,suspended)
 SELECT 'recipient-'||n, 'recipient-'||n||'@example.invalid',decode('00','hex'),plan_id,$2,n>1000
 FROM accounts CROSS JOIN generate_series(1,1010) AS n WHERE email=$1`, mail, now+86400)
	b := initialAnn("parallel")
	b["starts"] = now + 300
	saved := saveAnn(t, f, b, "publish")
	var before int64
	must(t, f.db.QueryRow(ctx, `SELECT count(*) FROM accounts WHERE NOT suspended AND closed_at=0`).Scan(&before))
	expect(t, before >= 1001, "recipient fixture incomplete")
	type result struct {
		issued bool
		err    error
	}
	run := func(when int64, want int) {
		t.Helper()
		results := make(chan result, 8)
		for range cap(results) {
			go func() { v, err := f.svc.IssueAnnouncement(ctx, when); results <- result{v, err} }()
		}
		claims := 0
		for range cap(results) {
			r := <-results
			must(t, r.err)
			if r.issued {
				claims++
			}
		}
		expect(t, claims == want, "publication claimed %d times", claims)
	}
	run(now+299, 0)
	run(now+300, 1)
	must(t, f.svc.Migrate(ctx))
	run(now+301, 0)
	var count, targets int64
	must(t, f.db.QueryRow(ctx, `SELECT count(*),count(DISTINCT target) FROM notification_events WHERE ref='parallel/1'`).Scan(&count, &targets))
	expect(t, count == before && targets == before, "duplicate or omitted audience (%d,%d)", count, targets)
	var stats []annStatsRow
	must(t, f.admin.Do(ctx, "GET", annPath+"/parallel/stats", nil, &stats))
	expect(t, len(stats) == 1 && stats[0].Targets == before && stats[0].Pending == before && stats[0].Readers == 0, "pre-dispatch snapshot mismatch")
	saveAnn(t, f, saved, "hide")
	run(now+302, 0)
	noticeCount(t, f, "SELECT count(*) FROM notification_messages WHERE resource='parallel'", 0)
}
