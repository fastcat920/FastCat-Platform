package terminal

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"slices"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/client"
)

type assistWorker struct {
	request string
	stop    context.CancelFunc
}

func (m *Engine) cancelAssistance(request string) {
	m.assistWorkers.Range(func(_, v any) bool {
		w := v.(*assistWorker)
		if request == "" || w.request == request {
			w.stop()
		}
		return true
	})
}

func (m *Engine) remoteDecision(ctx context.Context, b json.RawMessage) (any, error) {
	var in api.AssistCommand
	if json.Unmarshal(b, &in) != nil {
		return nil, invalid
	}
	if in.Action == "revoke" {
		m.cancelAssistance(in.Request)
	}
	var out api.AssistState
	if err := m.c.Do(ctx, "POST", "/v1/support/assist", b, &out); err != nil {
		return nil, err
	}
	approved := ""
	if in.Action == "allow" {
		approved = in.Request
	}
	m.syncAssistance(in.Thread, in.Round, out, approved)
	return out, nil
}

// Only live signed pages enter this method. Previews, unread prefetches,
// notification payloads and text messages cannot authorize device work.
func (m *Engine) syncAssistance(thread string, round int64, state api.AssistState, approved string) {
	if m.options.Desk || m.c.Token == "" || !id.MatchString(thread) || round <= 0 {
		return
	}
	for _, g := range state.Grants {
		if g.State != "granted" {
			m.cancelAssistance(g.ID)
		}
	}
	for _, job := range state.Tasks {
		if !job.Current || job.State != "queued" || !id.MatchString(job.ID) || !id.MatchString(job.Request) {
			continue
		}
		if job.Scope == "repair" && job.Request != approved {
			continue
		}
		owner := slices.IndexFunc(state.Grants, func(g api.AssistGrant) bool {
			return g.ID == job.Request && g.Current && g.Scope == job.Scope && g.Operation == job.Operation && g.State == "granted" && g.Expires > state.Now
		})
		if owner < 0 {
			continue
		}
		ctx, stop := context.WithTimeout(context.Background(), time.Duration(min(30, state.Grants[owner].Expires-state.Now))*time.Second)
		w := &assistWorker{job.Request, stop}
		if _, busy := m.assistWorkers.LoadOrStore(job.ID, w); busy {
			stop()
			continue
		}
		// Snapshot only the current member's allowlisted events while holding
		// the engine lock. Network requests must not block typing or revocation.
		snap := assistSnapshot{version: m.networkCache.view.Version, c: m.c, line: m.sess.PreferredLine, group: m.sess.PreferredGroup, connected: m.active != nil, configOK: m.feed == nil || m.feed.Last.Expires > time.Now().Unix()}
		snap.c.Rules = nil
		if job.Scope == "deep" && !m.logPaused {
			snap.events = assistLogs(m.toolEvents, time.Now())
		}
		go func() {
			defer m.assistWorkers.CompareAndDelete(job.ID, w)
			defer stop()
			m.executeAssistance(ctx, snap, api.AssistTaskCommand{Thread: thread, Round: round, Task: job.ID, Action: "claim"}, job)
		}()
	}
}

const assistTaskPath = "/v1/support/assist/task"

func (m *Engine) executeAssistance(ctx context.Context, snap assistSnapshot, cmd api.AssistTaskCommand, job api.AssistTask) {
	var ticket api.AssistTicket
	if err := snap.c.Do(ctx, "POST", assistTaskPath, cmd, &ticket); err != nil || !id.MatchString(ticket.Ticket) || ticket.Scope != job.Scope || ticket.Operation != job.Operation {
		return
	}
	cmd.Ticket = ticket.Ticket
	gate := cmd
	gate.Action = "check"
	check := func() bool { return ctx.Err() == nil && snap.c.Do(ctx, "POST", assistTaskPath, gate, nil) == nil }
	if !check() {
		return
	}
	switch ticket.Scope {
	case "basic", "deep":
		report, probe := m.assistReport(ctx, snap, ticket.Scope, check)
		if ctx.Err() != nil {
			return
		}
		if !check() {
			return
		}
		if report.Valid(ticket.Scope) {
			cmd.Result, cmd.Report, cmd.Probe = "done", &report, probe
		} else {
			cmd.Result = "failed"
		}
	case "repair":
		cmd.Result = m.repairAssistance(ctx, snap, ticket.Operation, check)
	default:
		cmd.Result = "failed"
	}
	cmd.Action = "finish"
	_ = snap.c.Do(ctx, "POST", assistTaskPath, cmd, nil)
}

type assistSnapshot struct {
	c                    client.Client
	line, group, version string
	connected, configOK  bool
	events               []api.AssistLog
}

func assistLogs(events []toolEvent, now time.Time) []api.AssistLog {
	var out []api.AssistLog
	for i := len(events) - 1; i >= 0 && len(out) < 20; i-- {
		e := events[i]
		at, err := time.ParseInLocation("2006-01-02 15:04:05", e.At, now.Location())
		if err != nil || at.After(now) || now.Sub(at) >= 30*time.Minute {
			continue
		}
		v := api.AssistLog{Action: e.Action, Code: e.Code, MinutesAgo: int(now.Sub(at) / time.Minute), Count: min(e.Count, 300)}
		if e.OK && e.Code == "" {
			v.Code = "ok"
		}
		if v.Valid() {
			out = append(out, v)
		}
	}
	return out
}

func (m *Engine) assistReport(ctx context.Context, snap assistSnapshot, scope string, check func() bool) (api.AssistReport, *api.AssistProbe) {
	var r api.AssistReport
	add := func(code, state string, ms int64) {
		r.Checks = append(r.Checks, api.AssistCheck{Code: code, State: state, MS: min(ms, 30000)})
	}
	run := func(code string, test func(context.Context) error) bool {
		begin := time.Now()
		step, cancel := context.WithTimeout(ctx, 3500*time.Millisecond)
		defer cancel()
		err := test(step)
		status := "ok"
		if err != nil {
			status = "failed"
			if errors.Is(err, context.DeadlineExceeded) || errors.Is(step.Err(), context.DeadlineExceeded) {
				status = "timeout"
			}
		}
		add(code, status, time.Since(begin).Milliseconds())
		return err == nil
	}
	if snap.configOK {
		add("config", "ok", 0)
	} else {
		add("config", "failed", 0)
	}
	var a api.Account
	if run("api", func(c context.Context) error { return snap.c.Do(c, "GET", "/v1/account", nil, &a) }) {
		if subscription(a, time.Now().Unix()).Status == "ok" {
			add("plan", "ok", 0)
		} else {
			add("plan", "blocked", 0)
		}
	} else {
		add("plan", "unknown", 0)
	}
	var n api.Network
	valid := false
	if run("network", func(c context.Context) error { var err error; n, err = snap.c.Network(c); return err }) {
		valid = len(n.Lines) > 0 && client.SelectionError(n, snap.line, snap.group) == nil
		if valid {
			r.StaleList = snap.version != "" && n.Version != "" && snap.version != n.Version
			add("selection", "ok", 0)
		} else {
			r.CanReset = !snap.connected && (snap.line != "" || snap.group != "") && len(n.Lines) > 0 && client.SelectionError(n, "", "") == nil
			add("selection", "blocked", 0)
		}
	} else {
		add("selection", "unknown", 0)
	}
	// A system extension can own the VPN outside this process.
	if snap.connected {
		add("vpn", "ok", 0)
	} else {
		add("vpn", "unknown", 0)
	}
	if scope != "deep" || !check() {
		return r, nil
	}
	r.Events = snap.events
	endpoint, err := url.Parse(snap.c.Base)
	if err == nil && endpoint.Hostname() != "" {
		run("dns", func(c context.Context) error {
			_, err := net.DefaultResolver.LookupNetIP(c, "ip", endpoint.Hostname())
			return err
		})
	} else {
		add("dns", "unknown", 0)
	}
	line, pos := client.DiagnosticLine(n, snap.line, snap.group)
	roots, err := m.roots(n)
	if !valid || err != nil || pos < 0 || len(n.Version) != 64 || !check() {
		add("handshake", "unknown", 0)
		return r, nil
	}
	// One server from the authenticated selection. No user traffic, browsing
	// targets or authorization grants are sent during this handshake.
	probe, stop := context.WithTimeout(ctx, 4*time.Second)
	defer stop()
	sample := client.Latency{Status: "timeout"}
	client.MeasureLatencies(probe, []api.Line{line}, roots, func(_ string, v client.Latency) { sample = v })
	status := sample.Status
	if status != "ok" && status != "timeout" {
		status = "failed"
	}
	add("handshake", status, sample.Millis)
	return r, &api.AssistProbe{Version: n.Version, Position: pos}
}
