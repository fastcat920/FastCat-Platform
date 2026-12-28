package control_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"strings"
	"sync"
	"testing"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/client"
)

func (f *fixture) guestClient(t *testing.T) client.Client {
	t.Helper()
	c := f.device(t)
	pub, e := c.Key.PublicKey()
	must(t, e)
	var v api.Session
	must(t, c.Do(t.Context(), "POST", "/v1/support/guest", map[string]any{"public_key": pub}, &v))
	c.Token = v.Token
	return c
}

func TestChatDesk(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t, time.Minute)
	f.publish(t, "127.0.0.1:5532")
	desk, staff := f.staffAccount(t, "desk", "support")
	other, backup := f.staffAccount(t, "other", "support")
	guest := f.guestClient(t)
	member := f.device(t)
	_, e := member.Login(ctx, mail, pass, "Mobile")
	must(t, e)
	post := func(c client.Client, path string, in, out any) error { return c.Do(ctx, "POST", "/v1/"+path, in, out) }
	status := func(c client.Client) api.Thread {
		t.Helper()
		var r api.Thread
		must(t, c.Do(ctx, "GET", "/v1/support/status", nil, &r))
		return r
	}
	var chat api.Thread
	must(t, post(guest, "support/open", nil, &chat))
	expect(t, !chat.Member && chat.ID != "" && status(member).ID == "", "visitor opened a member thread")
	expect(t, guest.Do(ctx, "GET", "/v1/account", nil, nil) != nil, "guest had member rights")
	var photo bytes.Buffer
	must(t, png.Encode(&photo, image.NewRGBA(image.Rect(0, 0, 16, 16))))
	photo.Write([]byte("must-be-stripped"))
	req := api.ChatPost{Thread: chat.ID, Key: "g1", Text: mail, Image: photo.Bytes()}
	junk := req
	junk.Image = []byte("<svg><script/></svg>")
	expect(t, post(guest, "support/send", junk, nil) != nil, "executable attachment accepted")
	concurrent(t, 6, func() error { return post(guest, "support/send", req, nil) })
	req.Text = "different"
	expect(t, errors.Is(post(guest, "support/send", req, nil), api.Error{Code: "conflict"}), "message key reused")
	query := api.ChatCursor{Thread: chat.ID}
	var page api.ChatPage
	must(t, post(guest, "support/messages", query, &page))
	expect(t, len(page.Messages) == 1 && page.Messages[0].File != "", "chat replay %+v", page)
	uri := "support/files/" + page.Messages[0].File
	var imageReply api.ChatPhoto
	must(t, guest.Do(ctx, "GET", "/v1/"+uri, nil, &imageReply))
	expect(t, !bytes.Contains(imageReply.Image, []byte("must-be-stripped")) && imageReply.Type == "image/png", "unsanitized image")
	expect(t, member.Do(ctx, "GET", "/v1/"+uri, nil, nil) != nil, "cross-account photo")
	expect(t, post(member, "support/messages", query, nil) != nil, "cross-account chat")
	expect(t, post(desk, "admin/support/messages", query, nil) != nil, "unclaimed thread")
	var queue []api.Thread
	must(t, desk.Do(ctx, "GET", "/v1/admin/support", nil, &queue))
	expect(t, len(queue) == 1 && !queue[0].Member && queue[0].Unread == 1, "unverified email became member")
	action := "admin/support/" + chat.ID + "/"
	var wg sync.WaitGroup
	var first, second error
	wg.Go(func() { first = post(desk, action+"claim", nil, nil) })
	wg.Go(func() { second = post(other, action+"claim", nil, nil) })
	wg.Wait()
	expect(t, (first == nil) != (second == nil), "seat race %v %v", first, second)
	if first != nil {
		desk, other = other, desk
		staff, backup = backup, staff
	}
	expect(t, other.Do(ctx, "GET", "/v1/admin/"+uri, nil, nil) != nil, "other seat saw photo")
	must(t, desk.Do(ctx, "GET", "/v1/admin/"+uri, nil, nil))
	must(t, post(desk, "admin/support/read", api.ChatRead{Thread: chat.ID, Seq: page.Messages[0].Seq}, nil))
	expect(t, status(guest).PeerSeen == page.Messages[0].Seq, "missing receipt")
	must(t, post(desk, "admin/support/send", api.ChatPost{Thread: chat.ID, Key: "a1", Text: "请登录后授权"}, nil))
	expect(t, status(guest).Unread == 1, "unread count")
	expect(t, post(desk, action+"diagnose", nil, nil) != nil, "visitor revealed details")
	proof := api.Code{Code: guest.Token}
	expect(t, post(member, "support/link", proof, nil) != nil, "unbound guest linked")
	web := guest
	web.Token = ""
	pub, e := web.Key.PublicKey()
	must(t, e)
	var session api.Session
	must(t, post(web, "auth/web", api.Login{Email: mail, Name: "Browser", Password: pass, Public: pub}, &session))
	web.Token = session.Token
	must(t, post(web, "support/link", proof, nil))
	expect(t, post(guest, "support/messages", query, nil) != nil && post(web, "support/link", proof, nil) != nil, "guest replay")
	expect(t, status(member).Member && !status(member).Assigned && status(member).Unread == 1, "guest transfer")
	must(t, post(desk, action+"claim", nil, nil))
	expect(t, post(desk, action+"diagnose", nil, nil) != nil, "no consent")
	allow := api.Consent{Thread: chat.ID, Owner: staff.ID, Scope: "diagnose", Seconds: 901}
	expect(t, post(member, "support/consent", allow, nil) != nil, "overlong consent")
	allow.Seconds = 300
	must(t, post(member, "support/consent", allow, nil))
	var report api.ServiceReport
	must(t, post(desk, action+"diagnose", nil, &report))
	expect(t, report.Available == 1 && report.Limit == 2 && report.Devices == 1, "bad summary %+v", report)
	blob, _ := json.Marshal(report)
	for _, secret := range []string{mail, "password", "token", "balance", "127.0.0.1", "commission"} {
		expect(t, !bytes.Contains(blob, []byte(secret)), "summary leaked %s", secret)
	}
	expect(t, post(other, action+"diagnose", nil, nil) != nil && post(desk, action+"refresh", nil, nil) != nil, "consent bleed")
	allow.Seconds = 0
	must(t, post(web, "support/consent", allow, nil))
	expect(t, post(desk, action+"diagnose", nil, nil) != nil, "consent not revoked")
	allow.Scope = "refresh"
	allow.Seconds = 60
	expect(t, post(web, "support/consent", allow, nil) != nil, "web granted device action")
	must(t, post(member, "support/consent", allow, nil))
	concurrent(t, 3, func() error { return post(desk, action+"refresh", nil, nil) })
	token := status(member).RefreshID
	expect(t, token != "" && status(web).RefreshID == "", "wrong refresh target")
	must(t, post(member, "support/refreshed", api.Code{Code: token}, nil))
	expect(t, post(member, "support/refreshed", api.Code{Code: token}, nil) != nil && post(desk, action+"refresh", nil, nil) != nil, "reused permission")
	allow.Scope = "diagnose"
	must(t, post(member, "support/consent", allow, nil))
	_, e = f.db.Exec(ctx, "UPDATE support_permissions SET expires=0")
	must(t, e)
	expect(t, post(desk, action+"diagnose", nil, nil) != nil, "expired consent")
	must(t, post(member, "support/consent", allow, nil))
	must(t, post(desk, action+"release", nil, nil))
	must(t, post(other, action+"claim", nil, nil))
	expect(t, post(other, action+"diagnose", nil, nil) != nil && post(member, "support/consent", allow, nil) != nil, "consent transferred")
	allow.Owner = backup.ID
	must(t, post(member, "support/consent", allow, nil))
	must(t, post(member, "auth/logout", nil, nil))
	expect(t, post(other, action+"diagnose", nil, nil) != nil, "logout kept permission alive")
	must(t, post(other, action+"close", nil, nil))
	expect(t, status(web).Closed, "close not applied")
	must(t, post(web, "support/send", api.ChatPost{Thread: chat.ID, Key: "opened", Text: "新的问题"}, nil))
	expect(t, !status(web).Closed && !status(web).Assigned, "did not reopen")
	doc := api.Article{ID: "help", Kind: "reply", Title: "新的问题", Body: "请描述您遇到的情况", Published: true}
	var published api.Article
	must(t, post(f.admin, "admin/content", doc, &published))
	expect(t, published.Revision == 1 && post(f.admin, "admin/content", doc, nil) != nil, "stale article")
	var docs []api.Article
	must(t, web.Do(ctx, "GET", "/v1/public/content", nil, &docs))
	expect(t, len(docs) == 0, "internal answer published")
	must(t, post(other, action+"claim", nil, nil))
	must(t, post(other, "admin/support/suggest", api.Suggest{Thread: chat.ID}, &docs))
	expect(t, len(docs) == 1 && docs[0].ID == "help", "knowledge matching")
	var notices int
	must(t, f.db.QueryRow(ctx, "SELECT count(*) FROM notices WHERE topic='message'").Scan(&notices))
	expect(t, notices == 3, "duplicate outbox")
}

func TestChatDeskAssistance(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t, time.Minute)
	f.publish(t, "127.0.0.1:5532")
	seat, agent := f.staffAccount(t, "helper", "support")
	member := f.device(t)
	_, err := member.Login(ctx, mail, pass, "Mobile")
	must(t, err)
	var th api.Thread
	must(t, member.Do(ctx, "POST", "/v1/support/open", nil, &th))
	input := map[string]any{"thread": th.ID, "round": th.Round}
	var result map[string]string
	must(t, member.Do(ctx, "POST", "/v1/support/self-check", input, &result))
	expect(t, len(result) == 2 && result["finding"] != "" && result["reply"] != "", "bad summary")
	msg := api.ChatPost{Thread: th.ID, Key: "needhelp", Text: "转人工"}
	must(t, member.Do(ctx, "POST", "/v1/support/send", msg, nil))
	path := "/v1/admin/support/" + th.ID + "/"
	must(t, seat.Do(ctx, "POST", path+"claim", nil, nil))
	expect(t, member.Do(ctx, "POST", "/v1/support/self-check", input, nil) != nil, "stale self-check")
	msg.Text = "为排查问题，请在会话中授权客服刷新线路。授权 5 分钟，可随时撤销。"
	must(t, seat.Do(ctx, "POST", "/v1/admin/support/send", msg, nil))
	var page api.ChatPage
	must(t, member.Do(ctx, "POST", "/v1/support/messages", api.ChatCursor{Thread: th.ID}, &page))
	expect(t, page.Assistance == "refresh" && page.AssistanceSeq > 0, "missing request")
	expect(t, seat.Do(ctx, "POST", path+"refresh", nil, nil) != nil, "auto-granted")
	expect(t, member.Do(ctx, "POST", "/v1/support/consent", api.Consent{Thread: th.ID, Owner: agent.ID, Scope: "diagnose", Seconds: 300, Round: page.Thread.Round + 1}, nil) != nil, "stale round")
	must(t, member.Do(ctx, "POST", "/v1/support/read", api.ChatRead{Thread: th.ID, Seq: page.AssistanceSeq}, nil))
	page = api.ChatPage{}
	must(t, member.Do(ctx, "POST", "/v1/support/messages", api.ChatCursor{Thread: th.ID}, &page))
	expect(t, page.Assistance == "", "repeated prompt")
}

func TestChatDeskQuotes(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t, time.Minute)
	seat, agent := f.staffAccount(t, "quoteseat", "support")
	noticeExec(t, f, "UPDATE accounts SET avatar=decode('abcd','hex') WHERE id=(SELECT account_id FROM staff WHERE id=$1)", agent.ID)
	member := f.device(t)
	_, err := member.Login(ctx, mail, pass, "Mobile")
	must(t, err)
	var th api.Thread
	must(t, member.Do(ctx, "POST", "/v1/support/open", nil, &th))
	var original, reply api.ChatMessage
	must(t, member.Do(ctx, "POST", "/v1/support/send", api.ChatPost{Thread: th.ID, Key: "original", Text: "转人工"}, &original))
	path := "/v1/admin/support/" + th.ID + "/"
	must(t, seat.Do(ctx, "POST", path+"claim", nil, nil))
	var claimed api.ChatPage
	must(t, member.Do(ctx, "POST", "/v1/support/messages", api.ChatCursor{Thread: th.ID, After: original.Seq}, &claimed))
	expect(t, bytes.Equal(claimed.Thread.OwnerAvatar, []byte{0xab, 0xcd}) && len(claimed.Thread.Avatar) == 0, "missing assigned portrait before first reply")
	post := api.ChatPost{Thread: th.ID, Round: original.Round, ReplyTo: original.Seq, Key: "answer", Text: "好的"}
	must(t, seat.Do(ctx, "POST", "/v1/admin/support/send", post, &reply))
	must(t, seat.Do(ctx, "POST", "/v1/admin/support/send", post, nil))
	post.ReplyTo = 0
	expect(t, seat.Do(ctx, "POST", "/v1/admin/support/send", post, nil) != nil, "retry changed reference")
	var page api.ChatPage
	must(t, member.Do(ctx, "POST", "/v1/support/messages", api.ChatCursor{Thread: th.ID, After: original.Seq}, &page))
	quote := page.Quotes[fmt.Sprint(reply.Seq)]
	display, _, _ := strings.Cut(mail, "@")
	expect(t, quote.Name == display && page.Messages[len(page.Messages)-1].Name == "quoteseat", "incorrect member or agent name")
	expect(t, quote.Seq == original.Seq && quote.Text == "转人工" && quote.Actor == "" && reply.Text == "好的", "wrong quote %+v", quote)
	post.Key = "member-reply"
	post.ReplyTo = reply.Seq
	var follow api.ChatMessage
	must(t, member.Do(ctx, "POST", "/v1/support/send", post, &follow))
	var deskPage api.ChatPage
	must(t, seat.Do(ctx, "POST", "/v1/admin/support/messages", api.ChatCursor{Thread: th.ID}, &deskPage))
	expect(t, deskPage.Quotes[fmt.Sprint(follow.Seq)].Name == "quoteseat", "agent quote name")
	expect(t, deskPage.Messages[len(deskPage.Messages)-1].Name == display && deskPage.Quotes[fmt.Sprint(reply.Seq)].Name == display, "member quote name")
	guest := f.guestClient(t)
	var another api.Thread
	must(t, guest.Do(ctx, "POST", "/v1/support/open", nil, &another))
	post.Thread = another.ID
	expect(t, guest.Do(ctx, "POST", "/v1/support/send", post, nil) != nil, "cross-thread quote")
	must(t, seat.Do(ctx, "POST", path+"close", nil, nil))
	post.Thread = th.ID
	post.Key = "newround"
	expect(t, member.Do(ctx, "POST", "/v1/support/send", post, nil) != nil, "cross-round quote")
}
