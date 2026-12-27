package control_test

import (
	"errors"
	"fastcat.local/platform/api"
	"testing"
	"time"
)

func TestContentReferenceAndSeatUsage(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t, time.Minute)
	staff, _ := f.staffAccount(t, "desk", "support")
	other, _ := f.staffAccount(t, "other", "support")
	guest := f.guestClient(t)
	type M = map[string]any
	const help = "/v1/public/guides/1"
	const article = "/v1/admin/content"
	const impact = "/v1/admin/content/guides/how/references"
	const edit = "/v1/admin/support/replies"
	const pick = "/v1/admin/support/snippets"
	const check = "/v1/admin/support/check-links"
	const link = "https://example.invalid/#/site?guide=1"
	const unavailable = "https://example.invalid/v1/public/downloads/windows/x64"
	g := M{"id": "how", "title": "guide", "body": "live", "kind": "guide", "published": true}
	must(t, f.admin.Do(ctx, "POST", article, g, nil))
	var doc api.Article
	must(t, guest.Do(ctx, "GET", help, nil, &doc))
	expect(t, doc.Body == "live" && doc.Editor == "" && doc.Published, "public document missing")
	block := api.Error{Code: "forbidden"}
	expect(t, errors.Is(staff.Do(ctx, "GET", impact, nil, nil), block), "staff saw other references")
	var warnings []string
	must(t, staff.Do(ctx, "POST", check, M{"body": link + " " + unavailable}, &warnings))
	expect(t, len(warnings) == 1, "stable and unavailable checks: %v", warnings)
	r := M{"id": "r1", "body": link, "kind": "reply", "published": true}
	must(t, staff.Do(ctx, "POST", edit, r, nil))
	var a struct {
		Active   int
		Revision string
		Titles   []string
	}
	must(t, f.admin.Do(ctx, "GET", impact, nil, &a))
	expect(t, a.Active == 1 && len(a.Titles) == 1 && a.Revision != "", "wrong reference count")
	g["revision"] = 1
	g["published"] = false
	expect(t, f.admin.Do(ctx, "POST", article, g, nil) != nil, "hid referenced document without preview")
	g["confirm_references"] = a.Revision
	r["id"] = "private"
	r["personal"] = true
	must(t, other.Do(ctx, "POST", edit, r, nil))
	expect(t, f.admin.Do(ctx, "POST", article, g, nil) != nil, "stale reference check")
	var results struct {
		Total int
		Items []M
	}
	must(t, staff.Do(ctx, "POST", pick, M{}, &results))
	expect(t, results.Total == 2, "hidden content leaked to another seat")
	var chat api.Thread
	must(t, guest.Do(ctx, "POST", "/v1/support/open", nil, &chat))
	must(t, guest.Do(ctx, "POST", "/v1/support/send", api.ChatPost{Thread: chat.ID, Key: "g1", Text: "help"}, nil))
	must(t, staff.Do(ctx, "POST", "/v1/admin/support/"+chat.ID+"/claim", nil, nil))
	msg := M{"thread": chat.ID, "text": link, "key": "a1", "reply": "r1", "reply_revision": 1}
	const send = "/v1/admin/support/send"
	must(t, staff.Do(ctx, "POST", send, msg, nil))
	must(t, staff.Do(ctx, "POST", send, msg, nil))
	msg["key"] = "a2"
	msg["reply"] = "private"
	expect(t, staff.Do(ctx, "POST", send, msg, nil) != nil, "used another seat's private reply")
	msg["reply"] = "r1"
	msg["text"] = "changed"
	expect(t, staff.Do(ctx, "POST", send, msg, nil) != nil, "attributed changed message")
	must(t, staff.Do(ctx, "POST", edit+"/search", M{"conditions": []M{{"field": "uses", "op": "=", "value": "1"}}}, &results))
	expect(t, results.Total == 1 && results.Items[0]["id"] == "r1", "duplicate or aborted reply counted")
	must(t, f.admin.Do(ctx, "GET", impact, nil, &a))
	expect(t, f.admin.Do(ctx, "POST", "/v1/admin/content/guide-order", M{"action": "delete", "name": "how", "revision": 1}, nil) != nil, "deleted referenced guide")
	expect(t, a.Active == 2 && len(a.Titles) == 1, "private title was exposed")
	g["confirm_references"] = a.Revision
	must(t, f.admin.Do(ctx, "POST", article, g, nil))
	expect(t, guest.Do(ctx, "GET", help, nil, nil) != nil, "read draft through old link")
	must(t, staff.Do(ctx, "POST", check, M{"body": link}, &warnings))
	expect(t, len(warnings) == 1, "missing disabled guide warning")
	msg["text"] = link
	expect(t, staff.Do(ctx, "POST", send, msg, nil) != nil, "resent broken reference")
	noticeCount(t, f, "SELECT uses FROM support_reply_usage WHERE article_id='r1'", 1)
	noticeExec(t, f, `INSERT INTO articles(id,title,body,kind,updated,revision,published) SELECT 'g-'||n,'guide-'||n,'help','guide',n,1,true FROM generate_series(1,220)n`)
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/content/guides/search", M{"conditions": []M{{"field": "title", "op": "=", "value": "guide-1"}}}, &results))
	expect(t, results.Total == 1, "missed document older than top 150")
}

func TestGuideCategoryVisibility(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	guest := f.guestClient(t)
	const categories = "/v1/admin/content/guide-categories"
	const content = "/v1/admin/content"
	a := api.Article{ID: "help", Kind: "guide", Title: "安装", Category: "入门", Body: "**安装**", Published: true}
	expect(t, f.admin.Do(ctx, "POST", content, a, nil) != nil, "unknown category")
	must(t, f.admin.Do(ctx, "POST", categories, map[string]string{"name": a.Category}, nil))
	var names []string
	must(t, f.admin.Do(ctx, "GET", categories, nil, &names))
	expect(t, len(names) == 1 && names[0] == a.Category, "category")
	must(t, f.admin.Do(ctx, "POST", content, a, nil))
	var items []api.Article
	must(t, guest.Do(ctx, "GET", "/v1/public/articles/web", nil, &items))
	expect(t, len(items) == 1 && items[0].Category == a.Category && items[0].Body == a.Body, "visible")
	a.Revision = 1
	a.Published = false
	must(t, f.admin.Do(ctx, "POST", content, a, nil))
	must(t, guest.Do(ctx, "GET", "/v1/public/articles/web", nil, &items))
	expect(t, len(items) == 0, "hidden")
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/content/guide-order", map[string]any{"action": "delete", "name": "help", "revision": 2}, nil))
	var result struct{ Total int }
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/content/guides/search", map[string]any{}, &result))
	expect(t, result.Total == 0, "deleted guide listed")
}

func TestGuideOrder(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	type M = map[string]any
	const path = "/v1/admin/content/guide-order"
	post := func(p string, v M) { must(t, f.admin.Do(ctx, "POST", p, v, nil)) }
	for _, n := range []string{"A", "B"} {
		post("/v1/admin/content/guide-categories", M{"name": n})
	}
	for _, n := range []string{"xx", "yy", "zz"} {
		post("/v1/admin/content", M{"id": n, "title": n, "category": "A", "body": "demo", "kind": "guide", "published": true})
	}
	post(path, M{"action": "categories", "order": []string{"B", "A"}})
	post(path, M{"action": "documents", "name": "A", "order": []string{"yy", "zz", "xx"}})
	post("/v1/admin/content", M{"id": "bb", "title": "B", "category": "B", "body": "demo", "kind": "guide", "published": true, "audience": "app"})
	guest := f.guestClient(t)
	for _, path := range []string{"/v1/public/articles/web", "/v1/public/content"} {
		var docs []api.Article
		must(t, guest.Do(ctx, "GET", path, nil, &docs))
		if path == "/v1/public/content" {
			expect(t, len(docs) == 4 && docs[0].ID == "bb", "app category order")
			docs = docs[1:]
		}
		expect(t, len(docs) == 3 && docs[0].ID == "yy" && docs[1].ID == "zz" && docs[2].ID == "xx", "public order")
	}
	post(path, M{"action": "rename", "name": "A", "target": "C"})
	expect(t, f.admin.Do(ctx, "POST", path, M{"action": "remove", "name": "C"}, nil) != nil, "nonempty category removed")
	post(path, M{"action": "remove", "name": "C", "target": "B"})
	var out struct {
		Items []struct {
			ID       string
			Category string
			Number   int `json:"guide_no"`
		}
	}
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/content/guides/search", M{}, &out))
	expect(t, len(out.Items) == 4 && out.Items[0].ID == "bb" && out.Items[1].ID == "yy" && out.Items[1].Category == "B" && out.Items[1].Number == 2, "wrong migrated order")
}
