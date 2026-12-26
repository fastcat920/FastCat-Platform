package control_test

import (
	"context"
	"testing"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/client"
)

type robot func(a, b string) (string, error)

func (r robot) Compose(_ context.Context, title, text string) (string, error) { return r(title, text) }

func TestLegacyConversationHandoff(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	staff, person := f.staffAccount(t, "support1", "support")
	other, _ := f.staffAccount(t, "support2", "support")
	c := f.device(t)
	_, err := c.Login(ctx, mail, pass, "member")
	must(t, err)
	post := func(client client.Client, path string, in, out any) error {
		return client.Do(ctx, "POST", "/v1/"+path, in, out)
	}
	var thread api.Thread
	must(t, post(c, "support/open", nil, &thread))
	must(t, post(c, "support/send", api.ChatPost{Thread: thread.ID, Key: "question", Text: "help, private " + mail}, nil))
	path := "admin/support/" + thread.ID + "/"
	must(t, post(staff, path+"claim", nil, nil))
	expect(t, post(staff, "admin/support/ticket", map[string]string{"thread": thread.ID}, nil) != nil, "obsolete workflow reachable")
	_, err = f.db.Exec(ctx, `INSERT INTO support_tickets(id,thread_id,topic,urgent,opened,opened_by) VALUES('legacy',$1,'billing',true,1,$2)`, thread.ID, person.ID)
	must(t, err)
	var doc api.Article
	must(t, post(f.admin, "admin/content", api.Article{Kind: "guide", Title: "help", Body: "See account", ID: "help", Published: true}, &doc))
	var private api.Article
	must(t, post(f.admin, "admin/content", api.Article{Kind: "reply", Title: "support", Body: "internal", ID: "private", Published: true}, &private))
	ai := api.DraftRequest{Thread: thread.ID, Article: "help", Revision: doc.Revision}
	var draft map[string]string
	expect(t, post(staff, "admin/support/draft", ai, nil) != nil, "provider disabled")
	f.svc.Drafts = robot(func(a, b string) (string, error) {
		if a != doc.Title || b != doc.Body {
			t.Error("data leaked")
		}
		return "Review manually", nil
	})
	raw := ai
	raw.Article = "private"
	expect(t, post(staff, "admin/support/draft", raw, nil) != nil, "shortcut leaked")
	must(t, post(staff, "admin/support/draft", ai, &draft))
	expect(t, draft["text"] == "Review manually", "draft")
	var count int
	must(t, f.db.QueryRow(ctx, "SELECT count(*) FROM support_messages").Scan(&count))
	expect(t, count == 1, "automatic send")
	release := make(chan struct{})
	start := make(chan struct{})
	f.svc.Drafts = robot(func(a, b string) (string, error) { close(start); <-release; return "Late", nil })
	result := make(chan error, 1)
	go func() { result <- post(staff, "admin/support/draft", ai, nil) }()
	select {
	case <-start:
	case <-time.After(4 * time.Second):
		close(release)
		t.Fatal("no request")
	}
	e := post(staff, path+"release", nil, nil)
	close(release)
	must(t, e)
	expect(t, <-result != nil, "draft delivered after handoff")
	must(t, post(other, path+"claim", nil, nil))
	must(t, post(other, path+"close", nil, nil))
	must(t, f.db.QueryRow(ctx, "SELECT count(*) FROM support_tickets WHERE id='legacy' AND resolved IS NULL").Scan(&count))
	expect(t, count == 1, "archive was modified")
}
