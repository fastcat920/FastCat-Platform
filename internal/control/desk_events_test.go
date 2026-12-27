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
