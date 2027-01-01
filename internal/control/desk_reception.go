package control

import (
	"context"
	_ "embed"
	"net/http"
	"strconv"
	"strings"
	"time"

	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
)

//go:embed desk_ai_guard.sql
var deskAIGuard string

func (s *Server) receptionRoutes(m *http.ServeMux) {
	m.HandleFunc("POST /v1/admin/support/{id}/summary", s.wrap(s.deskSummary, "admin"))
	m.HandleFunc("POST /v1/admin/support/{id}/handback", s.wrap(s.deskHandback, "admin"))
}

// The caller owns the thread row. Stick to the chosen side for this round,
// including while waiting for a person. A policy change cannot silently
// switch a queue back to an unattended model.
func routeDeskAI(ctx context.Context, tx pgx.Tx, thread string, seq int64, text string, now int64) (bool, error) {
	var active, human, file bool
	var channel string
	var replies int
	err := tx.QueryRow(ctx, `SELECT t.ai_active,t.human_only,t.channel,m.file_id IS NOT NULL,
 (SELECT count(*) FROM support_messages r WHERE r.thread_id=t.id AND r.round_no=t.round_no AND r.actor='desk/ai')
 FROM support_threads t JOIN support_messages m ON m.thread_id=t.id WHERE t.id=$1 AND m.seq=$2`, thread, seq).Scan(&active, &human, &channel, &file, &replies)
	if err != nil || human {
		return false, err
	}
	p, err := readDeskPolicy(ctx, tx)
	if err != nil {
		return false, err
	}
	mode := p.modeFor(channel, now)
	if mode == "manual" && !active {
		_, err = tx.Exec(ctx, "UPDATE support_threads SET human_only=true WHERE id=$1", thread)
		return false, err
	}
	reason := deskInputRisk(text)
	switch {
	case file:
		reason = "attachment"
	case mode == "manual" || p.AgentID == "":
		reason = "policy"
	case replies >= p.MaxRounds:
		reason = "limit"
	}
	if reason != "" {
		return true, deskFallback(ctx, tx, thread, seq, reason, now)
	}
	if !active && mode == "human_first" {
		var free bool
		err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM staff s LEFT JOIN notification_duty d ON d.staff_id=s.id
 WHERE notification_on_duty(s.id,$1) AND (SELECT count(*) FROM support_threads t WHERE t.assigned=s.id AND `+liveDeskThread+`)<least(coalesce(d.capacity,5),coalesce(d.max_capacity,50)))`, now).Scan(&free)
		if err != nil {
			return false, err
		}
		if free {
			_, err = tx.Exec(ctx, "UPDATE support_threads SET human_only=true WHERE id=$1", thread)
			return false, err
		}
	}
	if _, err = tx.Exec(ctx, "UPDATE support_threads SET ai_active=true WHERE id=$1", thread); err != nil {
		return false, err
	}
	if handled, e := offerAIAssistance(ctx, tx, thread, seq, p, text, now); e != nil || handled {
		return handled, e
	}
	return true, queueDeskAI(ctx, tx, thread, seq, p, now)
}

func deskFallback(ctx context.Context, tx pgx.Tx, thread string, seq int64, reason string, now int64) error {
	var round int64
	if err := tx.QueryRow(ctx, `UPDATE support_threads SET ai_active=false,human_only=true WHERE id=$1 AND NOT closed AND assigned IS NULL RETURNING round_no`, thread).Scan(&round); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "DELETE FROM desk_ai_jobs WHERE thread_id=$1", thread); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "UPDATE support_rounds SET handoff=$3 WHERE thread_id=$1 AND round_no=$2 AND handoff=''", thread, round, reason); err != nil {
		return err
	}
	// The first user question waiting for a person owns the clock; follow-ups
	// only update latest_seq. No AI answer is allowed to cancel that wait.
	if err := enqueueConversation(ctx, tx, thread, seq, false, "/human", now); err != nil {
		return err
	}
	p, err := readDeskPolicy(ctx, tx)
	if err != nil {
		return err
	}
	if p.Queue != "" {
		var waiting bool
		if err = tx.QueryRow(ctx, "SELECT assigned IS NULL FROM support_threads WHERE id=$1", thread).Scan(&waiting); err != nil {
			return err
		}
		if waiting {
			return deskSystemText(ctx, tx, api.Thread{ID: thread, Round: round}, "queue", p.Queue, now)
		}
	}
	return nil
}

func deskAnswer(ctx context.Context, tx pgx.Tx, thread string, seq, latest int64, text string, now int64, local bool) error {
	prefix := "answer-"
	if local {
		prefix = "business-"
	}
	if strings.TrimSpace(text) == "" || len(text) > 6000 || (!local && deskRisk(text) != "") {
		return deskFallback(ctx, tx, thread, seq, "risk", now)
	}
	var reply, round int64
	err := tx.QueryRow(ctx, `INSERT INTO support_messages(thread_id,round_no,actor,from_staff,sender,body,op_key,fingerprint,created)
 SELECT id,round_no,'desk/ai',true,'AI 助手',$3,$4,'',$5 FROM support_threads t WHERE t.id=$1 AND t.ai_active AND NOT t.closed AND t.assigned IS NULL AND NOT t.human_only
 AND (SELECT max(seq) FROM support_messages WHERE thread_id=t.id AND NOT from_staff)=$2
 ON CONFLICT DO NOTHING RETURNING seq,round_no`, thread, latest, text, prefix+strconv.FormatInt(seq, 10), now).Scan(&reply, &round)
	if err == pgx.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, "UPDATE support_threads SET latest=$2,staff_seen=greatest(staff_seen,$3) WHERE id=$1", thread, now, seq); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, "UPDATE support_rounds SET first_ai=greatest(started,$3) WHERE thread_id=$1 AND round_no=$2 AND first_ai=0", thread, round, now); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, "INSERT INTO notices(id,topic,ref,audience,created) VALUES($1,'message',$2,'customer',$3)", id(), strconv.FormatInt(reply, 10), now); err != nil {
		return err
	}
	return enqueueConversation(ctx, tx, thread, reply, true, text, now)
}

func (s *Server) deskHandback(q *request) (any, error) {
	round, err := deskActionRound(q)
	if err != nil {
		return nil, err
	}
	err = pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		t, err := threadFor(q, tx, q.r.PathValue("id"))
		if err != nil {
			return err
		}
		if round != 0 && round != t.Round {
			return conflict
		}
		p, err := readDeskPolicy(q, tx)
		if err != nil {
			return err
		}
		if p.modeFor(t.Channel, time.Now().Unix()) == "manual" || p.AgentID == "" {
			return aiDisabled
		}
		var valid bool
		if err = tx.QueryRow(q, `SELECT EXISTS(SELECT FROM support_ai_agents a JOIN support_ai_models m ON m.id IN (a.model,a.fallback) JOIN support_ai_providers p ON p.id=m.provider WHERE a.id=$1 AND a.enabled AND m.enabled AND p.enabled AND m.kind='chat')`, p.AgentID).Scan(&valid); err != nil {
			return err
		}
		if !valid {
			return aiDisabled
		}
		tag, err := tx.Exec(q, `UPDATE support_threads SET assigned=NULL WHERE id=$1 AND NOT EXISTS(SELECT FROM notification_waiting WHERE thread_id=$1)`, t.ID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return conflict
		}
		_, err = tx.Exec(q, "UPDATE support_threads SET ai_active=true,human_only=false,ai_handback_seq=coalesce((SELECT max(seq) FROM support_messages WHERE thread_id=$1),0) WHERE id=$1", t.ID)
		return err
	})
	return api.Result{OK: true}, err
}

// Local, bounded handover notes. No transcript or private diagnostic report
// is sent to a provider. The operator can edit the result before using it.
func (s *Server) deskSummary(q *request) (any, error) {
	var lines []string
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		t, err := threadFor(q, tx, q.r.PathValue("id"))
		if err != nil {
			return err
		}
		rows, err := tx.Query(q, `SELECT CASE WHEN NOT from_staff THEN '用户' WHEN actor='desk/ai' THEN 'AI' ELSE '客服' END,body,file_id IS NOT NULL
 FROM support_messages WHERE thread_id=$1 AND round_no=$2 AND actor<>'desk/system' ORDER BY seq DESC LIMIT 30`, t.ID, t.Round)
		if err != nil {
			return err
		}
		defer rows.Close()
		latest := map[string]string{}
		first := ""

		for rows.Next() {
			var who, text string
			var file bool
			if err = rows.Scan(&who, &text, &file); err != nil {
				return err
			}
			if file {
				text = "（含附件）"
			} else if deskRisk(text) != "" {
				text = "（需人工核实，详见会话）"
			} else {
				text = strings.Join(strings.Fields(text), " ")
				if r := []rune(text); len(r) > 90 {
					text = string(r[:90]) + "…"
				}
			}
			if who == "用户" {
				first = text
			}
			if latest[who] == "" {
				latest[who] = text
			}

		}
		if err := rows.Err(); err != nil {
			return err
		}
		if len(latest) > 0 {
			summary := []string{}
			if first != "" && first != latest["用户"] {
				summary = append(summary, "较早问题 · "+first)
			}
			for _, who := range []string{"用户", "AI", "客服"} {
				if latest[who] != "" {
					summary = append(summary, who+"最近发言 · "+latest[who])
				}
			}
			if t.WaitingSince > 0 {
				summary = append(summary, "待处理 · 客户正在等待回复")
			}
			var mayAssist bool
			if t.AssistRevision > 0 {
				if mayAssist, err = canInspectAssistance(q, tx); err != nil {
					return err
				}
			}
			if mayAssist {
				v, e := assistanceState(q, tx, t, time.Now().Unix(), false)
				if e != nil {
					return e
				}
				seen := map[string]bool{}
				for _, task := range v.Tasks {
					if len(seen) == 3 {
						break
					}
					if seen[task.Source] || task.Source == "" {
						continue
					}
					seen[task.Source] = true
					note := task.Source + " · " + task.Title
					if task.Finding != nil {
						note += " · " + task.Finding.Summary
					}
					summary = append(summary, note)
				}
				summary = append(summary, "接手后如需继续排查，请重新请求用户授权。")
			}
			lines = summary
		}
		return nil
	})
	return map[string]string{"text": strings.Join(lines, "\n")}, err
}
