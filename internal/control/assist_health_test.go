package control_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"fastcat.local/platform/api"
)

func TestAssistanceJoint(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	f.publish(t, "127.0.0.1:5532")
	manager, _ := f.staffAccount(t, "assist-observer", "manager")
	seat, _ := f.staffAccount(t, "assist-check", "support")
	checkTrend := func(want int) {
		t.Helper()
		var v struct {
			Incidents []struct {
				Affected      int
				Server, Issue string
			}
		}
		must(t, manager.Do(ctx, "GET", "/v1/admin/assistance", nil, &v))
		if want == 0 {
			expect(t, len(v.Incidents) == 0, "unexpected aggregation %+v", v.Incidents)
			return
		}
		expect(t, len(v.Incidents) == 1 && v.Incidents[0].Affected == want && v.Incidents[0].Server == f.line.Name && v.Incidents[0].Issue == "handshake", "incorrect aggregation %+v", v.Incidents)
	}
	for i := 0; i < 3; i++ {
		user := fmt.Sprintf("affected%d@example.invalid", i)
		must(t, f.admin.Do(ctx, "POST", "/v1/admin/accounts", api.NewAccount{Email: user, Password: pass, Plan: "test", Expires: time.Now().Add(time.Hour).Unix()}, nil))
		c := f.device(t)
		c.LiveAssistance = true
		_, err := c.Login(ctx, user, pass, "phone")
		must(t, err)
		var th api.Thread
		must(t, c.Do(ctx, "POST", "/v1/support/open", nil, &th))
		must(t, c.Do(ctx, "POST", "/v1/support/send", api.ChatPost{Thread: th.ID, Key: "assist", Text: "请协助"}, nil))
		must(t, c.Do(ctx, "POST", "/v1/support/messages", api.ChatCursor{Thread: th.ID}, nil))
		base := "/v1/admin/support/" + th.ID + "/"
		must(t, seat.Do(ctx, "POST", base+"claim", nil, nil))
		var v api.AssistState
		read := func() {
			t.Helper()
			v = api.AssistState{}
			must(t, seat.Do(ctx, "POST", base+"assist", api.AssistCommand{Round: th.Round, Action: "state"}, &v))
		}
		read()
		must(t, seat.Do(ctx, "POST", base+"assist", api.AssistCommand{Round: th.Round, Action: "request", Target: v.Devices[0].Target, Scope: "deep", Key: "go"}, &v))
		g := v.Grants[0]
		noticeExec(t, f, "UPDATE assist_grants SET created=created-5 WHERE id=$1", g.ID)
		path := "/v1/support/assist"
		must(t, c.Do(ctx, "POST", path, api.AssistCommand{Thread: th.ID, Round: th.Round, Request: g.ID, Action: "allow"}, &v))
		run := func(task, version, expectIssue string) {
			t.Helper()
			in := api.AssistTaskCommand{Thread: th.ID, Round: th.Round, Task: task, Action: "claim"}
			var ticket api.AssistTicket
			must(t, c.Do(ctx, "POST", path+"/task", in, &ticket))
			in.Action = "finish"
			in.Result = "done"
			in.Ticket = ticket.Ticket
			in.Report = &api.AssistReport{}
			for _, k := range []string{"config", "api", "plan", "network", "selection", "vpn", "dns", "handshake"} {
				state := "ok"
				if k == "handshake" {
					state = "timeout"
				}
				in.Report.Checks = append(in.Report.Checks, api.AssistCheck{Code: k, State: state})
			}
			in.Probe = &api.AssistProbe{Version: "user-supplied-line", Position: 0}
			expect(t, c.Do(ctx, "POST", path+"/task", in, nil) != nil, "accepted free-form input")
			in.Probe.Version = version
			if expectIssue == "handshake" {
				in.Probe.Position = 5
				expect(t, c.Do(ctx, "POST", path+"/task", in, nil) != nil, "accepted nonexistent line")
				in.Probe.Position = 0
			}
			must(t, c.Do(ctx, "POST", path+"/task", in, nil))
			read()
			saved := v.Tasks[0]
			expect(t, saved.Finding != nil && saved.Finding.Issue == expectIssue && strings.Contains(saved.Detail, "服务端核对") && !strings.Contains(saved.Detail, "127.0.0.1") && !strings.Contains(saved.Detail, user), "joint analysis mismatch %+v", saved.Finding)
		}
		n, err := c.Network(ctx)
		must(t, err)
		expect(t, len(n.Lines) == 1, "no sample")
		run(v.Tasks[0].ID, n.Version, "handshake")
		if i < 2 {
			checkTrend(0)
		} else {
			checkTrend(3)
		}
		if i == 0 {
			for j, expected := range []string{"handshake", "changed"} {
				noticeExec(t, f, "UPDATE assist_tasks SET created=created-30 WHERE request_id=$1", g.ID)
				must(t, seat.Do(ctx, "POST", base+"assist", api.AssistCommand{Round: th.Round, Action: "run", Request: g.ID, Key: fmt.Sprintf("next%d", j)}, &v))
				ver := n.Version
				if expected == "changed" {
					ver = api.Hash([]byte("outdated"))
				}
				run(v.Tasks[0].ID, ver, expected)
				checkTrend(0)
			}
		}
	}
	noticeExec(t, f, "UPDATE assist_tasks SET finished=finished-905 WHERE finding IS NOT NULL")
	checkTrend(0)
}
