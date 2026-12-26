package control_test

import (
	"errors"
	"fastcat.local/platform/api"
	"testing"
	"time"
)

func TestDeskRoundGreetingAndReopen(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	manager, _ := f.staffAccount(t, "roundmgr", "manager")
	staff, _ := f.staffAccount(t, "roundseat", "support")
	const path = "/v1/admin/support/policy"
	var p map[string]any
	must(t, manager.Do(ctx, "GET", path, nil, &p))
	p["welcome"] = "welcome"
	p["queue"] = "waiting"
	must(t, manager.Do(ctx, "POST", path, p, nil))
	g := f.guestClient(t)
	var th api.Thread
	must(t, g.Do(ctx, "POST", "/v1/support/open", nil, &th))
	expect(t, th.Channel == "guest" && th.State == "new", "new guest state")
	send := func(key string) {
		var msg api.ChatMessage
		must(t, g.Do(ctx, "POST", "/v1/support/send", api.ChatPost{Thread: th.ID, Text: key, Key: key}, &msg))
		expect(t, msg.Source == "user" && msg.Actor == "", "user source")
	}
	send("question")
	send("question")
	send("followup")
	messages := func() api.ChatPage {
		var page api.ChatPage
		must(t, g.Do(ctx, "POST", "/v1/support/messages", api.ChatCursor{Thread: th.ID}, &page))
		return page
	}
	page := messages()
	expect(t, page.Thread.Round == 1 && page.Thread.State == "waiting" && page.Thread.WaitingSince > 0 && len(page.Messages) == 4 && page.Messages[1].Source == "system" && page.Messages[2].Text == "waiting", "greeting or queue")
	action := "/v1/admin/support/" + th.ID + "/"
	must(t, staff.Do(ctx, "POST", action+"claim", nil, nil))
	expect(t, messages().Thread.State == "human", "missing owner")
	must(t, staff.Do(ctx, "POST", "/v1/admin/support/send", api.ChatPost{Thread: th.ID, Text: "reply", Key: "reply"}, nil))
	must(t, staff.Do(ctx, "POST", action+"close", nil, nil))
	send("question")
	expect(t, messages().Thread.State == "closed", "old retry reopened thread")
	send("new")
	page = messages()
	expect(t, page.Thread.Round == 2 && page.Thread.State == "waiting" && len(page.Messages) == 8 && page.Messages[4].Source == "human" && page.Messages[4].Actor == "" && page.Messages[5].Round == 2, "reopened thread")
	must(t, staff.Do(ctx, "POST", action+"claim", nil, nil))
	post := api.ChatPost{Thread: th.ID, Key: "prepared", Text: "saved draft", Round: 1}
	expect(t, errors.Is(staff.Do(ctx, "POST", "/v1/admin/support/send", post, nil), api.Error{Code: "conflict"}), "sent a stale desk draft")
	post.Round = 2
	must(t, staff.Do(ctx, "POST", "/v1/admin/support/send", post, nil))
	expect(t, len(messages().Messages) == 9, "wrong round accepted")
	noticeCount(t, f, "SELECT count(*) FROM support_rounds WHERE thread_id=$1 AND ended>0 AND first_human>0 AND seat<>''", 1, th.ID)
}
