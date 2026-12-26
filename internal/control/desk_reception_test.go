package control_test

import (
	"errors"
	"fastcat.local/platform/api"
	"strings"
	"testing"
	"time"
)

func TestDeskHumanBoundary(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	enableWorkerModel(t, f)
	staff, who := f.staffAccount(t, "takeover", "support")
	g := f.guestClient(t)
	var th api.Thread
	must(t, g.Do(ctx, "POST", "/v1/support/open", nil, &th))
	path := "/v1/admin/support/" + th.ID + "/"
	send := func(k, text string) {
		t.Helper()
		must(t, g.Do(ctx, "POST", "/v1/support/send", api.ChatPost{Thread: th.ID, Key: k, Text: text}, nil))
	}
	state := func(want string) {
		t.Helper()
		var status api.Thread
		must(t, g.Do(ctx, "GET", "/v1/support/status", nil, &status))
		expect(t, status.State == want, "state %s != %s", status.State, want)
	}
	send("a", "如何切换节点")
	state("ai")
	must(t, staff.Do(ctx, "POST", path+"claim", nil, nil))
	state("human")
	noticeCount(t, f, "SELECT count(*) FROM desk_ai_jobs", 0)
	expect(t, staff.Do(ctx, "POST", path+"handback", nil, nil) != nil, "handed unresolved chat to AI")
	must(t, staff.Do(ctx, "POST", "/v1/admin/support/send", api.ChatPost{Thread: th.ID, Key: "staff", Text: "已处理"}, nil))
	must(t, staff.Do(ctx, "POST", path+"handback", nil, nil))
	state("ai")
	request := api.ChatPost{Thread: th.ID, Key: "b", Text: "转人工", Round: 1}
	handoff := func() error { return g.Do(ctx, "POST", "/v1/support/send", request, nil) }
	must(t, handoff())
	must(t, handoff())
	request.Key = "other-device"
	expect(t, errors.Is(handoff(), api.Error{Code: "conflict"}), "duplicate handoff from a second device")
	state("waiting")
	send("c", "如何切换节点")
	state("waiting")
	noticeCount(t, f, "SELECT count(*) FROM desk_ai_jobs", 0)
	noticeCount(t, f, "SELECT count(*) FROM notification_waiting WHERE first_seq<latest_seq", 1)
	must(t, staff.Do(ctx, "POST", path+"claim", nil, nil))
	send("d", "验证码 123456")
	var summary struct{ Text string }
	must(t, staff.Do(ctx, "POST", path+"summary", nil, &summary))
	expect(t, !strings.Contains(summary.Text, "123456") && strings.Contains(summary.Text, "已处理"), "summary filtering")
	must(t, staff.Do(ctx, "POST", path+"close", nil, nil))
	expect(t, staff.Do(ctx, "POST", path+"summary", nil, nil) != nil, "summary remained available after close")
	expect(t, errors.Is(handoff(), api.Error{Code: "conflict"}), "stale handoff reopened a closed thread")
	send("e", "如何切换节点")
	state("ai")
	expect(t, errors.Is(handoff(), api.Error{Code: "conflict"}), "stale handoff affected a new round")
	state("ai")
	send("f", "支付后想退款")
	state("waiting")
	noticeCount(t, f, "SELECT count(*) FROM desk_ai_jobs", 0)
	must(t, staff.Do(ctx, "POST", path+"claim", nil, nil))
	must(t, staff.Do(ctx, "POST", path+"close", nil, nil))
	noticeExec(t, f, "UPDATE desk_policy SET config=jsonb_set(config,'{mode}',to_jsonb('human_first'::text))")
	must(t, staff.Do(ctx, "POST", "/v1/admin/support/duty", map[string]any{"mode": "on", "capacity": 2, "autoAssign": true, "revision": 0}, nil))
	send("g", "如何切换节点")
	state("human")
	noticeCount(t, f, "SELECT count(*) FROM support_threads WHERE assigned=$1", 1, who.ID)
}
