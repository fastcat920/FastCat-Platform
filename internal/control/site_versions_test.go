package control_test

import (
	"fastcat.local/platform/api"
	"testing"
	"time"
)

func TestSiteRevisionHistoryAndTaskScope(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	publisher, _ := f.staffAccount(t, "site-publisher", "publisher")
	noticeExec(t, f, `INSERT INTO site_pages(page,locale,revision,title,body,published,actor,updated)
 SELECT 'intro',locale,i,'edition-'||i,locale,i=25,'test',1 FROM generate_series(1,231)i CROSS JOIN unnest(array['zh','en'])locale`)
	type M = map[string]any
	const history = "/v1/admin/site/history/intro/zh"
	var page struct {
		Total int
		Items []struct {
			Body, Title string
			Revision    int
		}
	}
	must(t, publisher.Do(ctx, "POST", history, M{"offset": 200}, &page))
	expect(t, page.Total == 231 && len(page.Items) == 31 && page.Items[30].Revision == 1, "history pagination lost old version")
	for _, r := range page.Items {
		expect(t, r.Body == "zh", "cross-language data")
	}
	must(t, publisher.Do(ctx, "POST", history, M{"conditions": []M{{"field": "published", "op": "=", "value": "true"}}}, &page))
	expect(t, page.Total == 1 && page.Items[0].Revision == 25, "history wrong current page")
	expect(t, publisher.Do(ctx, "POST", "/v1/admin/site/history/not-a-page/en", M{}, nil) != nil, "unknown page admitted")
	var visible []M
	must(t, f.device(t).Do(ctx, "GET", "/v1/public/site", nil, &visible))
	expect(t, len(visible) == 0, "legacy pages still served")
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/content", api.Article{ID: "only-reply", Kind: "reply", Title: "reply", Body: "answer", Published: true, Audience: "all"}, nil))
	var result struct {
		Total int
		Items []struct{ Page, Result, Reference string }
	}
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/tasks/search", M{}, &result))
	expect(t, result.Total == 0, "ordinary edits counted as releases %+v", result)
}
