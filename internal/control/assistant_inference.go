package control

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/supportai"
	"github.com/jackc/pgx/v5"
)

var aiDisabled = api.Error{Code: "ai_disabled"}
var aiFailed = api.Error{Code: "ai_failed"}

func (s *Server) aiSource(q *request) (any, error) {
	var in struct {
		URL, Ref string
		Paths    []string
	}
	if q.decode(&in) != nil || !supportai.PublicURL(in.URL, false) {
		return nil, api.Error{Code: "ai_url"}
	}
	if !s.throttle(q.r, "source-"+q.staff.ID, 15) {
		return nil, api.Error{Code: "retry_later"}
	}
	if in.Paths != nil {
		result, err := supportai.GitHub(q, s.AssistantTransport, in.URL, in.Ref, in.Paths)
		if err != nil || !aiText(result["body"], 1, 200000) {
			return nil, api.Error{Code: "ai_github"}
		}
		return result, nil
	}
	name, body, e := supportai.Website(q, s.AssistantTransport, in.URL)
	if e != nil || !aiText(body, 1, 200000) {
		return nil, api.Error{Code: "ai_source"}
	}
	return map[string]string{"name": name, "body": body}, nil
}

type aiConnection struct {
	supportai.Connection
	inputRate, outputRate, budget float64
	id, kind, modelID             string
	revision, providerRevision    int64
}

func (s *Server) aiConnect(q context.Context, model, provider string) (aiConnection, error) {
	c := aiConnection{modelID: model}
	var sealed []byte
	e := s.DB.QueryRow(q, `SELECT p.id,p.name,p.protocol,p.endpoint,p.secret,p.revision,
 coalesce(m.kind,''),coalesce(m.model,''),coalesce(m.max_tokens,0),coalesce(m.revision,0),coalesce(m.input_rate,0),coalesce(m.output_rate,0),coalesce(m.daily_budget,0)
 FROM support_ai_providers p LEFT JOIN support_ai_models m ON m.provider=p.id AND m.id=$1 AND m.enabled
 WHERE p.enabled AND (($1<>'' AND m.id=$1) OR ($1='' AND p.id=$2))`, model, provider).Scan(
		&c.id, &c.Provider, &c.Protocol, &c.Endpoint, &sealed, &c.providerRevision, &c.kind, &c.Model, &c.MaxTokens, &c.revision, &c.inputRate, &c.outputRate, &c.budget)
	if errors.Is(e, pgx.ErrNoRows) {
		return c, aiDisabled
	}
	if e != nil {
		return c, e
	}
	if c.budget > 0 {
		var spent float64
		if err := s.DB.QueryRow(q, `SELECT coalesce(sum(cost),0) FROM support_ai_usage WHERE model_id=$1 AND at>=$2`, model, (time.Now().Unix()+28800)/86400*86400-28800).Scan(&spent); err != nil {
			return c, err
		}
		if spent >= c.budget {
			return c, api.Error{Code: "ai_budget"}
		}
	}
	key, e := s.aiCipher().Open(nil, nil, sealed, aiBinding(c.id, c.Protocol, c.Endpoint))
	if e != nil {
		return c, api.Error{Code: "ai_key"}
	}
	c.Key = string(key)
	c.Transport = s.AssistantTransport
	return c, nil
}

func (s *Server) aiLog(q *request, c aiConnection, purpose string, started time.Time, used supportai.Usage, err error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(q), time.Second)
	defer cancel()
	s.recordAIUsage(ctx, c, purpose, started, used, err)
}

func (s *Server) recordAIUsage(ctx context.Context, c aiConnection, purpose string, started time.Time, used supportai.Usage, err error) {
	reason := ""
	var failure supportai.Failure
	switch {
	case err == nil:
	case errors.As(err, &failure):
		reason = string(failure)
	case errors.Is(err, context.DeadlineExceeded):
		reason = "timeout"
	case errors.Is(err, errUnverified):
		reason = "unsafe_answer"
	default:
		reason = "invalid"
	}
	cost := (float64(used.Input)*c.inputRate + float64(used.Output)*c.outputRate) / 1e6
	_, _ = s.DB.Exec(ctx, `INSERT INTO support_ai_usage(provider,model,purpose,success,input_tokens,output_tokens,duration,at,provider_id,model_id,reason,cost) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`, c.Provider, c.Model, purpose, err == nil, used.Input, used.Output, time.Since(started).Milliseconds(), started.Unix(), c.id, c.modelID, reason, cost)
}

func (s *Server) aiDiscover(q *request) (any, error) {
	var rec api.AIRecord
	if q.decode(&rec) != nil || !shortName.MatchString(rec.ID) {
		return nil, bad
	}
	if !s.throttle(q.r, "models-"+q.staff.ID, 12) {
		return nil, api.Error{Code: "retry_later"}
	}
	c, e := s.aiConnect(q, "", rec.ID)
	if e != nil {
		return nil, e
	}
	if rec.Revision != c.providerRevision {
		return nil, conflict
	}
	choices, e := c.Discover(q)
	if e != nil {
		return nil, api.Error{Code: "ai_discovery"}
	}
	return choices, nil
}

func (s *Server) aiTest(q *request) (any, error) {
	var rec api.AIRecord
	if q.decode(&rec) != nil || !shortName.MatchString(rec.ID) {
		return nil, bad
	}
	if !s.throttle(q.r, "model-test-"+q.staff.ID, 20) {
		return nil, api.Error{Code: "retry_later"}
	}
	c, e := s.aiConnect(q, rec.ID, "")
	if e != nil {
		return nil, e
	}
	if rec.Revision != c.revision {
		return nil, conflict
	}
	start := time.Now()
	var used supportai.Usage
	if c.kind == "chat" {
		c.MaxTokens = min(128, c.MaxTokens)
		_, used, e = c.Complete(q, "This is a connection test.", "Reply with OK.")
	} else {
		_, used, e = c.Embed(q, []string{"FastCat"})
	}
	s.aiLog(q, c, "test", start, used, e)
	if e != nil {
		return nil, aiFailed
	}
	return map[string]int64{"duration": time.Since(start).Milliseconds()}, nil
}

// Checking a thread is separate from composing the prompt. Only the explicit
// question and scoped knowledge are inputs. Never copy support_messages.
func (s *Server) aiGenerate(q *request) (any, error) {
	if q.r.Pattern != "POST /v1/admin/support/ai/draft" || q.r.Header.Get("Accept") != "application/x-ndjson" {
		return s.generateAnswer(q, nil)
	}
	started := false
	send := func(frame any) error {
		if !started {
			q.w.Header().Set("Content-Type", "application/x-ndjson")
			q.w.Header().Set("X-Accel-Buffering", "no")
			started = true
		}
		if e := json.NewEncoder(q.w).Encode(frame); e != nil {
			return e
		}
		return http.NewResponseController(q.w).Flush()
	}
	result, err := s.generateAnswer(q, func(chunk string) error { return send(map[string]string{"delta": chunk}) })
	if err != nil {
		if !started {
			return nil, err
		}
		_ = send(map[string]string{"error": "ai_failed"})
		return nil, nil
	}
	_ = send(map[string]any{"answer": result})
	return nil, nil
}
func (s *Server) generateAnswer(q *request, emit func(string) error) (any, error) {
	var in struct {
		Agent, Question, Thread string
		Simulation              bool
		Previous                []string
		Revision                int64
	}
	draft := q.r.Pattern == "POST /v1/admin/support/ai/draft"
	if q.decode(&in) != nil || draft != (in.Thread != "") || !shortName.MatchString(in.Agent) || in.Revision < 1 || !aiText(in.Question, 1, 1500) {
		return nil, bad
	}
	if draft && deskRisk(in.Question) != "" {
		return nil, api.Error{Code: "ai_sensitive"}
	}
	if !s.throttle(q.r, "draft-"+q.staff.ID, 20) {
		return nil, api.Error{Code: "retry_later"}
	}
	var a api.AIAgent
	check := func() error {
		return pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
			if draft {
				if _, err := threadFor(q, tx, in.Thread); err != nil {
					return err
				}
			}
			return tx.QueryRow(q, aiAgentSelect+" WHERE a.id=$1 AND a.revision=$2 AND a.enabled", in.Agent, in.Revision).Scan(
				&a.ID, &a.Revision, &a.Name, &a.Profession, &a.Description, &a.Instructions, &a.Model, &a.Fallback, &a.Scope, &a.Collections, &a.Detail, &a.Markdown, &a.Datetime, &a.Enabled, &a.Autonomous, &a.Business, &a.Dialogue)
		})
	}
	if err := check(); err != nil {
		return nil, err
	}
	if len(in.Previous) > 30 || (len(in.Previous) > 0 && (!in.Simulation || draft)) {
		return nil, bad
	}
	var history []string
	merged := 1
	if in.Simulation && !draft {
		if a.Dialogue.WaitMS > 0 {
			parts := strings.Split(in.Question, "\n")
			clean := []string{}
			for _, part := range parts {
				part = strings.TrimSpace(part)
				if part != "" && (!a.Dialogue.Compact || len(clean) == 0 || part != clean[len(clean)-1]) {
					clean = append(clean, part)
				}
			}
			if len(clean) == 0 {
				return nil, bad
			}
			merged = len(clean)
			in.Question = strings.Join(clean, "\n")
			if deskIntent(strings.Join(clean, "")) != "" {
				in.Question = strings.Join(clean, "")
			}
		}
		size := len(in.Question)
		for i := len(in.Previous) - 1; i >= 0 && len(history)+1 < a.Dialogue.Turns; i-- {
			txt := strings.TrimSpace(in.Previous[i])
			if txt == "" {
				continue
			}
			if a.Dialogue.Follow && i == len(in.Previous)-1 && deskIntent(txt) != "" && deskFollow(in.Question) != "" {
				in.Question = map[string]string{"plan": "我的套餐", "order": "订单状态", "devices": "我的设备", "nodes": "可用节点"}[deskFollow(in.Question)]
			}
			if deskIntent(txt) != "" || deskRisk(txt) != "" || size+len(txt) > 6000 {
				break
			}
			size += len(txt)
			history = append(history, txt)
		}
	}
	if draft && a.Business {
		intent := deskIntent(in.Question)
		if intent != "" {
			verifyAccess := func() error {
				if intent != "versions" && intent != "store" {
					if !q.seatCan("diagnose") || intent == "order" && !q.seatCan("orders") {
						return forbidden
					}
					if e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
						t, e := threadFor(q, tx, in.Thread)
						if e != nil {
							return e
						}
						if !t.Mine || t.DiagnoseUntil <= time.Now().Unix() {
							return forbidden
						}
						var account string
						var until int64
						if tx.QueryRow(q, "SELECT account_id FROM support_threads WHERE id=$1", in.Thread).Scan(&account) != nil || tx.QueryRow(q, validPermission, in.Thread, q.staff.ID, "diagnose", time.Now().Unix(), account).Scan(&until) != nil {
							return forbidden
						}
						return nil
					}); e != nil {
						return e
					}
				}
				return check()
			}
			if e := verifyAccess(); e != nil {
				return nil, e
			}
			text, e := s.businessReply(q, in.Thread, intent)
			if e != nil {
				return nil, e
			}
			if e = verifyAccess(); e != nil {
				return nil, e
			}
			return api.AIAnswer{Text: text, Model: "面板只读查询", Sources: []api.KnowledgeMatch{}}, nil
		}
	}
	if in.Simulation && !draft && deskIntent(in.Question) != "" {
		if !a.Business {
			return nil, api.Error{Code: "ai_business_disabled"}
		}
		text, err := s.businessReply(q, "", deskIntent(in.Question))
		return api.AIAnswer{Merged: merged, Context: []string{in.Question}, Text: text, Model: "面板只读查询 · 访客模拟", Sources: []api.KnowledgeMatch{}}, err
	}
	if in.Simulation {
		if draft {
			return nil, bad
		}
		if deskRisk(in.Question) != "" {
			return nil, api.Error{Code: "ai_sensitive"}
		}
		policy, e := readDeskPolicy(q, s.DB)
		if e != nil {
			return nil, e
		}
		ctx, cancel := context.WithTimeout(q, time.Duration(policy.AITimeoutSeconds)*time.Second)
		defer cancel()
		result := api.AIAnswer{Merged: merged, Sources: []api.KnowledgeMatch{}}
		for i := len(history) - 1; i >= 0; i-- {
			result.Context = append(result.Context, history[i])
		}
		result.Context = append(result.Context, in.Question)
		if a.Dialogue.Compact && len(result.Context) > 1 {
			items := make([]dialogueItem, 0, len(result.Context))
			for i := len(result.Context) - 1; i >= 0; i-- {
				items = append(items, dialogueItem{"user", result.Context[i]})
			}
			items = compactDialogue(items)
			result.Context = nil
			for i := len(items) - 1; i >= 0; i-- {
				result.Context = append(result.Context, items[i].Text)
			}
		}
		result.Text, e = s.deskAnswer(ctx, a.ID, in.Question, &result, nil)
		if e != nil {
			return nil, api.Error{Code: "ai_" + deskFailure(e)}
		}
		if e = check(); e != nil {
			return nil, e
		}
		return result, nil
	}
	selected := a.Collections
	switch a.Scope {
	case "none":
		selected = []string{}
	case "all":
		selected = nil
	case "selected":
		if len(selected) == 0 {
			return nil, conflict
		}
	}
	ctx, cancel := context.WithTimeout(q, 17*time.Second)
	defer cancel()
	sources, e := s.aiMatches(ctx, q, in.Question, selected, 4, true)
	if e != nil {
		return nil, e
	}
	system, references := supportai.Prompt(a, sources)
	purpose := "debug"
	if draft {
		purpose = "draft"
	}
	var last error = aiDisabled
	for i, model := range []string{a.Model, a.Fallback} {
		if model == "" || ctx.Err() != nil {
			break
		}
		if i > 0 {
			if err := check(); err != nil {
				return nil, err
			}
		}
		c, err := s.aiConnect(q, model, "")
		if err != nil || c.kind != "chat" {
			if err != nil && !errors.Is(err, aiDisabled) {
				last = err
			}
			continue
		}
		call := ctx
		stop := func() {}
		if i == 0 && a.Fallback != "" {
			call, stop = context.WithTimeout(ctx, 8*time.Second)
		}
		start := time.Now()
		sent := false
		if emit != nil {
			var lastCheck time.Time
			c.Emit = func(chunk string) error {
				if time.Since(lastCheck) > 300*time.Millisecond {
					if err := check(); err != nil {
						return err
					}
					lastCheck = time.Now()
				}
				sent = true
				return emit(chunk)
			}
		}
		answer, used, err := c.Complete(call, system, references+"问题\n"+strings.TrimSpace(in.Question))
		stop()
		s.aiLog(q, c, purpose, start, used, err)
		if sent && err != nil {
			return nil, aiFailed
		}
		if err != nil {
			last = aiFailed
			continue
		}
		// A handoff or permission change during the network call invalidates the result.
		if err = check(); err != nil {
			return nil, err
		}
		return api.AIAnswer{Text: answer, Model: c.Model, Fallback: i > 0, Sources: sources}, nil
	}
	return nil, last
}
