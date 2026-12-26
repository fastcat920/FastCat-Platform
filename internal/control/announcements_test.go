package control_test

import (
	"fastcat.local/platform/api"
	"testing"
	"time"
)

type annMap = map[string]any

const annPath = "/v1/admin/announcements"

func initialAnn(id string) annMap {
	return annMap{"id": id, "title": "计划维护", "body": "详情内容", "policy": annMap{"level": "important", "site": true, "member": true, "app": true}}
}
func saveAnn(t *testing.T, f *fixture, a annMap, action string) annMap {
	t.Helper()
	var out annMap
	must(t, f.admin.Do(t.Context(), "POST", annPath, annMap{"action": action, "article": a}, &out))
	return out
}
func TestAnnouncementPublishing(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	now := time.Now().Unix()
	view := func(want int) {
		t.Helper()
		for _, path := range []string{"/v1/public/articles/web", "/v1/public/content"} {
			var list []api.Article
			must(t, f.admin.Do(ctx, "GET", path, nil, &list))
			expect(t, len(list) == want, "unexpected public visibility %s %d", path, len(list))
		}
	}
	fail := func(a annMap) {
		t.Helper()
		expect(t, f.admin.Do(ctx, "POST", annPath, annMap{"action": "publish", "article": a}, nil) != nil, "should be rejected")
	}
	a := initialAnn("operations")
	draft := saveAnn(t, f, a, "draft")
	view(0)
	fail(a)
	draft["starts"] = now + 1000
	draft["ends"] = now + 800
	fail(draft)
	draft["ends"] = now + 1200
	scheduled := saveAnn(t, f, draft, "publish")
	view(0)
	expect(t, scheduled["round"] == float64(1), "first publication")
	scheduled["starts"] = now - 100
	active := saveAnn(t, f, scheduled, "publish")
	view(1)
	fail(scheduled)
	pinned := saveAnn(t, f, active, "pin")
	expect(t, pinned["pinned"] == true && pinned["round"] == active["round"], "pin should not resend")
	pinned["title"] = "计划维护（修订）"
	edited := saveAnn(t, f, pinned, "publish")
	expect(t, edited["round"] == pinned["round"], "silent edit")
	again := saveAnn(t, f, edited, "again")
	expect(t, again["round"] == float64(2), "manual reminder")
	noticeExec(t, f, "UPDATE articles SET ann_ends=$1 WHERE id='operations'", now)
	view(0)
	hidden := saveAnn(t, f, again, "hide")
	view(0)
	saveAnn(t, f, hidden, "remove")
	var all []annMap
	must(t, f.admin.Do(ctx, "GET", annPath, nil, &all))
	expect(t, len(all) == 0, "deleted visible")
	noticeCount(t, f, "SELECT count(*) FROM article_edits WHERE id='operations'", 8)
	for _, p := range []annMap{{"level": "unknown", "app": true}, {"level": "normal"}, {"app": true, "platforms": []string{"x"}}, {"app": true, "platforms": []string{"ios", "ios"}}} {
		b := initialAnn("rejected")
		b["policy"] = p
		fail(b)
	}
}
func TestAnnouncementLegacyScope(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	v := api.Article{ID: "old-notice", Title: "已有公告", Body: "内容", Published: true, Kind: "notice", Audience: "app"}
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/content", v, nil))
	must(t, f.svc.Migrate(ctx))
	var all []annMap
	must(t, f.admin.Do(ctx, "GET", annPath, nil, &all))
	expect(t, len(all) == 1 && all[0]["published"] == true && all[0]["number"] != nil && all[0]["round"] == float64(0), "legacy import")
	saveAnn(t, f, all[0], "pin")
	var list []api.Article
	must(t, f.admin.Do(ctx, "GET", "/v1/public/articles/web", nil, &list))
	expect(t, len(list) == 0, "private app notice became public")
	v.Revision = 2
	expect(t, f.admin.Do(ctx, "POST", "/v1/admin/content", v, nil) != nil, "legacy editor overrode targeting")
}
