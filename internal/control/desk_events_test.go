package control_test

import (
	"bufio"
	"context"
	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/client"
	"testing"
	"time"
)

func TestDeskEventScope(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	staff, _ := f.staffAccount(t, "desk", "support")
	a, b := f.guestClient(t), f.guestClient(t)
	var chat api.Thread
	must(t, a.Do(ctx, "POST", "/v1/support/open", nil, &chat))
	open := func(c client.Client, path string) <-chan string {
		req, e := c.Request(ctx, "GET", path, nil)
		must(t, e)
		res, e := f.server.Client().Do(req)
		must(t, e)
		expect(t, res.StatusCode == 200 && res.Header.Get("Content-Type") == "text/event-stream", "stream status %d", res.StatusCode)
		events := make(chan string, 10)
		go func() {
			defer res.Body.Close()
			defer close(events)
			scan := bufio.NewScanner(res.Body)
			for scan.Scan() {
				if scan.Text() != "" {
					events <- scan.Text()
				}
			}
		}()
		select {
		case data := <-events:
			expect(t, data == "data: sync", "initial sync missing")
		case <-ctx.Done():
			t.Fatal("timeout")
		}
		return events
	}
	desk := open(staff, "/v1/admin/support/events")
	own := open(a, "/v1/support/events")
	other := open(b, "/v1/support/events")
	time.Sleep(250 * time.Millisecond)
	for _, ch := range []<-chan string{desk, own, other} {
		select {
		case <-ch:
		default:
		}
	}
	req := api.ChatPost{Thread: chat.ID, Key: "g1", Text: "hello"}
	must(t, a.Do(ctx, "POST", "/v1/support/send", req, nil))
	for _, ch := range []<-chan string{desk, own} {
		select {
		case data := <-ch:
			expect(t, data == "data: sync", "unexpected data")
		case <-time.After(time.Second):
			t.Fatal("no live event")
		}
	}
	select {
	case <-other:
		t.Fatal("unrelated visitor notified")
	case <-time.After(150 * time.Millisecond):
	}
}

func TestMemberLiveStaffReply(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	desk, _ := f.staffAccount(t, "liveseat", "support")
	member := f.device(t)
	_, err := member.Login(ctx, mail, pass, "Mobile")
	must(t, err)
	var thread api.Thread
	must(t, member.Do(ctx, "POST", "/v1/support/open", nil, &thread))
	must(t, member.Do(ctx, "POST", "/v1/support/send", api.ChatPost{Thread: thread.ID, Key: "open1", Text: "转人工"}, nil))
	must(t, desk.Do(ctx, "POST", "/v1/admin/support/"+thread.ID+"/claim", nil, nil))
	req, err := member.Request(ctx, "GET", "/v1/support/events", nil)
	must(t, err)
	resp, err := f.server.Client().Do(req)
	must(t, err)
	defer resp.Body.Close()
	events := bufio.NewScanner(resp.Body)
	// The stream starts with a snapshot hint, then LISTEN confirms subscription.
	next := func() {
		t.Helper()
		for events.Scan() {
			if events.Text() == "data: sync" {
				return
			}
		}
		t.Fatal("missing SSE sync", events.Err())
	}
	next()
	next()
	var before api.Thread
	must(t, member.Do(ctx, "GET", "/v1/support/status", nil, &before))
	start := time.Now()
	post := api.ChatPost{Thread: thread.ID, Key: "live1", Text: "welcome"}
	must(t, desk.Do(ctx, "POST", "/v1/admin/support/send", post, nil))
	ack := time.Since(start)
	next()
	var after api.Thread
	must(t, member.Do(ctx, "GET", "/v1/support/status", nil, &after))
	elapsed := time.Since(start)
	t.Logf("admin ack %v, event and unread refresh %v", ack, elapsed)
	expect(t, after.Unread == before.Unread+1 && elapsed < time.Second, "late or wrong unread %d -> %d after %v", before.Unread, after.Unread, elapsed)
}
