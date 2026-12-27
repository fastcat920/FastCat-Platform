package control_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"fastcat.local/platform/api"
)

const ratingPath = "/v1/support/rating"

func TestDeskRatingTerminal(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t, time.Minute)
	seat, _ := f.staffAccount(t, "judge", "support")
	member := f.openTerminal(t, false, localKey{f.device(t).Key.(signer)}, "")
	callTerminal(t, member, "login", api.Login{Email: mail, Password: pass}, nil)
	var th api.Thread
	callTerminal(t, member, "supportOpen", nil, &th)
	path := "/v1/admin/support/" + th.ID + "/"
	status := func() api.Thread {
		t.Helper()
		var s api.Thread
		var p api.ChatPage
		callTerminal(t, member, "supportStatus", nil, &s)
		callTerminal(t, member, "supportMessages", api.ChatCursor{Thread: th.ID}, &p)
		expect(t, s.CanRate == p.Thread.CanRate && s.Rating == p.Thread.Rating, "inconsistent projections")
		return s
	}
	round := func(key string, reply bool) {
		t.Helper()
		callTerminal(t, member, "supportSend", api.ChatPost{Thread: th.ID, Key: key, Text: "question"}, nil)
		must(t, seat.Do(ctx, "POST", path+"claim", nil, nil))
		if reply {
			must(t, seat.Do(ctx, "POST", "/v1/admin/support/send", api.ChatPost{Thread: th.ID, Key: key, Text: "answer"}, nil))
		}
		s := status()
		expect(t, !s.CanRate && s.Rating == 0, "open round was rateable or inherited a score")
		must(t, seat.Do(ctx, "POST", path+"close", nil, nil))
	}
	input := func(n int, rating int) map[string]any {
		return map[string]any{"thread": th.ID, "round": n, "rating": rating}
	}
	reject := func(n, rating int, code string) {
		t.Helper()
		raw, err := json.Marshal(input(n, rating))
		must(t, err)
		got := member.Invoke("supportRating", string(raw))
		expect(t, strings.Contains(got, code), "rejected score returned %s", got)
	}
	round("first", false)
	expect(t, !status().CanRate, "unanswered chat was rateable")
	reject(1, 5, "conflict")
	round("second", true)
	expect(t, status().CanRate, "missing human rating prompt")
	reject(1, 5, "conflict")
	reject(2, 0, "invalid_input")
	reject(2, 6, "invalid_input")
	var result api.Result
	callTerminal(t, member, "supportRating", input(2, 4), &result)
	got := status()
	expect(t, result.OK && got.Rating == 4 && !got.CanRate, "score missing")
	reject(2, 2, "conflict")
	round("third", true)
	noticeExec(t, f, "UPDATE support_rounds SET ended=$2 WHERE thread_id=$1 AND round_no=3", th.ID, time.Now().Unix()-86400)
	expect(t, !status().CanRate, "expired round was rateable")
	reject(3, 5, "conflict")
	must(t, f.svc.Migrate(ctx))
	noticeCount(t, f, "SELECT count(*) FROM support_rounds WHERE thread_id=$1 AND rating=4 AND round_no=2", 1, th.ID)
}

func TestDeskRatingGuestRaceAndMerge(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t, time.Minute)
	member := f.device(t)
	_, err := member.Login(ctx, mail, pass, "Desktop")
	must(t, err)
	var g, m api.Thread
	guest := f.guestClient(t)
	must(t, member.Do(ctx, "POST", "/v1/support/open", nil, &m))
	must(t, guest.Do(ctx, "POST", "/v1/support/open", nil, &g))
	must(t, guest.Do(ctx, "POST", "/v1/support/send", api.ChatPost{Thread: g.ID, Key: "initial", Text: "question"}, nil))
	noticeExec(t, f, `UPDATE support_rounds SET first_ai=started WHERE thread_id=$1`, g.ID)
	noticeExec(t, f, `UPDATE support_threads SET closed=true WHERE id=$1`, g.ID)
	vote := map[string]any{"thread": g.ID, "round": 1, "rating": 5}
	expect(t, errors.Is(member.Do(ctx, "POST", ratingPath, vote, nil), api.Error{Code: "forbidden"}), "member rated another visitor")
	done := make(chan error, 2)
	for range 2 {
		go func() { done <- guest.Do(ctx, "POST", ratingPath, vote, nil) }()
	}
	success := 0
	for range 2 {
		err := <-done
		if err == nil {
			success++
		} else if !errors.Is(err, api.Error{Code: "conflict"}) {
			t.Fatal(err)
		}
	}
	expect(t, success == 1, "concurrent vote counted %d times", success)
	web := guest
	web.Token = ""
	key, err := web.Key.PublicKey()
	must(t, err)
	var session api.Session
	must(t, web.Do(ctx, "POST", "/v1/auth/web", api.Login{Email: mail, Name: "Browser", Password: pass, Public: key}, &session))
	web.Token = session.Token
	var linked api.Thread
	must(t, web.Do(ctx, "POST", "/v1/support/link", api.Code{Code: guest.Token}, &linked))
	expect(t, linked.ID == m.ID && linked.Rating == 5 && !linked.CanRate, "rating lost on account link")
	noticeCount(t, f, "SELECT count(*) FROM support_rounds WHERE rating=5", 1)
}

func TestDeskStatsWindowAndPrivacy(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t, time.Minute)
	manager, _ := f.staffAccount(t, "reporting", "manager")
	staff, seat := f.staffAccount(t, "agent", "support")
	noticeExec(t, f, `INSERT INTO notification_duty(staff_id,supervisor) VALUES($1,true) ON CONFLICT(staff_id) DO UPDATE SET supervisor=true`, seat.ID)
	const base = "/v1/admin/support/stats/"
	expect(t, errors.Is(staff.Do(ctx, "GET", base+"7", nil, nil), api.Error{Code: "forbidden"}), "non-manager supervisor saw aggregate")
	expect(t, errors.Is(manager.Do(ctx, "GET", base+"8", nil, nil), api.Error{Code: "invalid_input"}), "unexpected range")
	type metrics struct {
		ID, Name                                                                                                                                  string
		AIClosed, AIOnly, P90, Requested, Takeovers, Failures, Total, Open, Closed, Human, AI, Handoff, AIHandoff, FirstReplies, Rated, Satisfied int
		FirstResponseSeconds, AverageRating                                                                                                       float64
	}
	type result struct {
		Days       int
		Start, End int64
		Summary    metrics
		Seats      []metrics
	}
	var thread api.Thread
	guest := f.guestClient(t)
	must(t, guest.Do(ctx, "POST", "/v1/support/open", nil, &thread))
	load := func(days int) result {
		t.Helper()
		var raw json.RawMessage
		var out result
		must(t, manager.Do(ctx, "GET", base+strconv.Itoa(days), nil, &raw))
		expect(t, !bytes.Contains(raw, []byte(thread.ID)) && !bytes.Contains(raw, []byte("@")), "leaked customer details")
		must(t, json.Unmarshal(raw, &out))
		expect(t, out.Days == days && (out.Start+8*3600)%86400 == 0 && out.End >= out.Start+int64(days-1)*86400 && out.End < out.Start+int64(days)*86400, "invalid calendar window")
		return out
	}
	empty := load(1)
	expect(t, empty.Summary.Total == 0 && empty.Seats != nil && len(empty.Seats) == 0, "empty totals")
	const insert = `INSERT INTO support_rounds(thread_id,round_no,channel,started,seat,first_human,first_ai,ended,handoff,rating)
 VALUES($1,$2,'guest',$3,$4,$5,$6,$7,$8,$9)`
	today := empty.Start
	noticeExec(t, f, insert, thread.ID, 1, today, seat.ID, today+2, today, today+2, "takeover", 5)
	noticeExec(t, f, insert, thread.ID, 2, today, seat.ID, today+5, 0, today+6, "", 2)
	noticeExec(t, f, insert, thread.ID, 3, today, "", 0, 0, 0, "linked", 0)
	noticeExec(t, f, insert, thread.ID, 4, today-1, "", 0, today-1, today, "", 4)
	noticeExec(t, f, insert, thread.ID, 5, today-7*86400, "", 0, 0, 0, "requested", 0)
	noticeExec(t, f, insert, thread.ID, 6, today-30*86400, "", 0, 0, 0, "", 0)
	day := load(1)
	a := day.Summary
	expect(t, a.Takeovers == 1 && a.Failures == 0 && a.Total == 3 && a.Closed == 2 && a.Open == 1 && a.Human == 2 && a.AI == 1 && a.Handoff == 1 && a.AIHandoff == 1, "today totals %+v", a)
	expect(t, a.FirstReplies == 2 && a.FirstResponseSeconds == 3.5 && a.Rated == 2 && a.Satisfied == 1 && a.AverageRating == 3.5, "wrong averages %+v", a)
	expect(t, len(day.Seats) == 1 && day.Seats[0].ID == seat.ID && day.Seats[0].Name == seat.Name && day.Seats[0].Total == 2 && day.Seats[0].Rated == 2, "seat split %+v", day.Seats)
	week, month := load(7), load(30)
	expect(t, week.Summary.AIOnly == 1 && week.Summary.AIClosed == 2 && a.AIOnly == 0 && a.P90 == 5, "AI attribution or latency mismatch")
	expect(t, week.Summary.Total == 4 && week.Summary.Satisfied == 2 && month.Summary.Requested == 1 && month.Summary.Total == 5 && month.Summary.Handoff == 2 && month.Summary.AIHandoff == 1, "lookback mismatch")
}
