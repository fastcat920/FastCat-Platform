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
	const help = "/v1/public/guides/how"
	const article = "/v1/admin/content"
	const impact = "/v1/admin/content/guides/how/references"
	const edit = "/v1/admin/support/replies"
	const pick = "/v1/admin/support/snippets"
	const check = "/v1/admin/support/check-links"
	const link = "https://example.invalid/#/site?guide=how"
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
