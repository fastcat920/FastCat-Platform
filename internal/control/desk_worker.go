package control

import (
	"context"
	_ "embed"
	"errors"
	"log"
	"strings"
	"sync"
	"time"

	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
)

//go:embed desk_worker.sql
var deskWorkerSchema string

// Before the merge cutoff, a follow-up supersedes even an in-flight
// question. An idempotent replay cannot extend the deadline or steal a lease.
func queueDeskAI(ctx context.Context, tx pgx.Tx, thread string, seq int64, policy deskPolicy, now int64) error {
	var d api.DialogueSettings
	if err := tx.QueryRow(ctx, "SELECT dialogue FROM support_ai_agents WHERE id=$1", policy.AgentID).Scan(&d); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return deskFallback(ctx, tx, thread, seq, "unavailable", now)
		}
		return err
	}
	// Once the merge window is exhausted, preserve the in-flight lease.
	// The next batch is promoted in the same transaction as the first reply.
	tag, err := tx.Exec(ctx, `UPDATE desk_ai_jobs SET pending_seq=$2,pending_at=coalesce(pending_at,statement_timestamp())
 WHERE thread_id=$1 AND greatest(seq,pending_seq)<$2 AND
 (pending_seq>0 OR (lease<>'' AND burst_start+$3::int*interval '1 millisecond'<=statement_timestamp()))`, thread, seq, d.MaxWaitMS)
	if err != nil || tag.RowsAffected() > 0 {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO desk_ai_jobs(thread_id,seq,round_no,agent_id,policy_revision,queued_at,deadline,ready_at)
 SELECT t.id,m.seq,t.round_no,$3,$4,$5,$6,statement_timestamp()+$7::int*interval '1 millisecond' FROM support_threads t JOIN support_messages m
 ON m.thread_id=t.id AND m.round_no=t.round_no AND NOT m.from_staff
 WHERE t.id=$1 AND m.seq=$2 AND t.ai_active AND NOT t.human_only AND NOT t.closed AND t.assigned IS NULL
 ON CONFLICT(thread_id) DO UPDATE SET seq=excluded.seq,round_no=excluded.round_no,agent_id=excluded.agent_id,
 ready_at=least(excluded.ready_at,desk_ai_jobs.burst_start+$8::int*interval '1 millisecond'),policy_revision=excluded.policy_revision,queued_at=excluded.queued_at,deadline=least(excluded.deadline,ceil(extract(epoch from desk_ai_jobs.burst_start))::bigint+($8::int+999)/1000+$9::int),lease='',lease_until=0
 WHERE excluded.seq>greatest(desk_ai_jobs.seq,desk_ai_jobs.pending_seq)`, thread, seq, policy.AgentID, policy.Revision, now, now+int64(policy.AITimeoutSeconds+(d.WaitMS+999)/1000), d.WaitMS, d.MaxWaitMS, policy.AITimeoutSeconds)
	return err
}

type deskAIJob struct {
	thread, agent, lease, question, intent string
	settings                               api.DialogueSettings
	seq, deadline, pending                 int64
}

// Called with the conversation locked both before inference and at commit.
// Lock order is thread, then job. Nothing here holds a lock during inference.
func inspectDeskJob(ctx context.Context, tx pgx.Tx, thread string, expected *deskAIJob) (deskAIJob, string, error) {
	job := deskAIJob{thread: thread}
	var active, file bool
	var leaseUntil, revision int64
	var channel string
	now := time.Now().Unix()
	err := tx.QueryRow(ctx, `SELECT j.seq,j.pending_seq,j.agent_id,j.policy_revision,j.deadline,j.lease,j.lease_until,t.channel,
 coalesce(m.body,''),m.file_id IS NOT NULL,
 t.ai_active AND NOT t.closed AND NOT t.human_only AND t.assigned IS NULL AND t.round_no=j.round_no
 AND coalesce(m.seq=j.seq,false)
 AND greatest(j.seq,j.pending_seq)=(SELECT max(seq) FROM support_messages WHERE thread_id=t.id AND round_no=t.round_no AND NOT from_staff)
 AND NOT EXISTS (SELECT FROM support_messages newer
 WHERE newer.thread_id=t.id AND newer.round_no=t.round_no AND newer.seq>j.seq
 AND newer.from_staff AND newer.actor<>'desk/system' AND newer.seq<>j.prior_reply)
 AND ((t.account_id IS NULL AND t.guest_until>$2) OR EXISTS(
 SELECT FROM accounts a WHERE a.id=t.account_id AND NOT a.suspended AND a.closed_at=0))
 FROM desk_ai_jobs j JOIN support_threads t ON t.id=j.thread_id
 LEFT JOIN LATERAL (SELECT seq,body,file_id FROM support_messages
 WHERE thread_id=t.id AND round_no=t.round_no AND NOT from_staff AND seq<=j.seq ORDER BY seq DESC LIMIT 1) m ON true
 WHERE t.id=$1 FOR UPDATE OF j`, thread, now).Scan(&job.seq, &job.pending, &job.agent, &revision, &job.deadline, &job.lease, &leaseUntil, &channel, &job.question, &file, &active)
	if errors.Is(err, pgx.ErrNoRows) {
		return deskAIJob{}, "", nil
	}
	if err != nil {
		return deskAIJob{}, "", err
	}
	if expected == nil {
		if leaseUntil > now && job.deadline > now {
			return deskAIJob{}, "", nil
		}
	} else if job.seq != expected.seq || job.lease != expected.lease || (leaseUntil <= now && job.deadline > now) {
		return deskAIJob{}, "", nil
	}
	if !active {
		return job, "discard", nil
	}
	if job.deadline <= now {
		return job, "timeout", nil
	}
	if file || strings.TrimSpace(job.question) == "" || deskInputRisk(job.question) != "" {
		return job, "risk", nil
	}
	var policy deskPolicy
	err = tx.QueryRow(ctx, "SELECT config,revision FROM desk_policy WHERE singleton FOR SHARE").Scan(&policy, &policy.Revision)
	if err != nil {
		return deskAIJob{}, "", err
	}
	if policy.Revision != revision || policy.AgentID != job.agent || policy.modeFor(channel, time.Now().Unix()) == "manual" {
		return job, "policy", nil
	}
	err = tx.QueryRow(ctx, "SELECT dialogue FROM support_ai_agents WHERE id=$1 AND enabled", job.agent).Scan(&job.settings)
	if errors.Is(err, pgx.ErrNoRows) {
		return job, "unavailable", nil
	}
	if err != nil {
		return deskAIJob{}, "", err
	}
	job.intent = deskIntent(job.question)
	follow := deskFollow(job.question)
	allowFollow := job.settings.Follow && job.settings.Turns > 0 && follow != ""
	if job.intent == "" && (job.settings.WaitMS > 0 || allowFollow) {
		// Limit to the current round and stop at the most recent reply. Never
		// send a prior business answer to the provider to interpret a follow-up.
		var parts []string
		var local bool
		err = tx.QueryRow(ctx, `WITH recent AS (
 SELECT m.seq,m.from_staff,m.body,m.actor='desk/ai' AND m.op_key LIKE 'business-%' AS business
 FROM support_messages m JOIN desk_ai_jobs j ON j.thread_id=m.thread_id AND j.round_no=m.round_no
 WHERE m.thread_id=$1 AND m.seq<$2 AND m.actor<>'desk/system' AND m.created>=$3
 AND m.seq>j.prior_question AND m.seq>(SELECT ai_handback_seq FROM support_threads WHERE id=m.thread_id)
 ORDER BY m.seq DESC LIMIT 6
 ), last_reply AS (SELECT seq,business FROM recent WHERE from_staff ORDER BY seq DESC LIMIT 1)
 SELECT ARRAY(SELECT body FROM recent WHERE seq>coalesce((SELECT seq FROM last_reply),0) ORDER BY seq),
 coalesce((SELECT business FROM last_reply),false)`, thread, job.seq, now-int64(job.settings.Minutes*60)).Scan(&parts, &local)
		if err != nil {
			return deskAIJob{}, "", err
		}
		if job.settings.WaitMS > 0 && len(parts) > 0 {
			combined := strings.Join(parts, "") + job.question
			job.intent = deskIntent(combined)
			local = deskIntent(parts[len(parts)-1]) != ""
			if job.intent == "" && !(allowFollow && local) && deskRisk(combined) != "" {
				return job, "risk", nil
			}
		}
		if job.intent == "" && allowFollow && local {
			job.intent = follow
		}
	}
	if job.intent == "" && follow != "" && deskRisk(job.question) != "" {
		return job, "risk", nil
	}
	if job.intent != "" {
		var allowed bool
		if err = tx.QueryRow(ctx, "SELECT EXISTS(SELECT FROM support_ai_agents WHERE id=$1 AND enabled AND business FOR SHARE)", job.agent).Scan(&allowed); err != nil {
			return deskAIJob{}, "", err
		}
		if !allowed {
			return job, "business_disabled", nil
		}
		return job, "", nil
	}
	var usable bool
	err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM support_ai_agents a
 JOIN support_ai_models m ON m.id IN(a.model,a.fallback)
 JOIN support_ai_providers p ON p.id=m.provider
 WHERE a.id=$1 AND a.enabled AND m.kind='chat' AND m.enabled AND p.enabled FOR SHARE OF a,m,p)`, job.agent).Scan(&usable)
	if err != nil {
		return deskAIJob{}, "", err
	}
	if !usable {
		return job, "unavailable", nil
	}
	return job, "", nil
}

// Dequeue and persist the reply or handoff atomically. On rollback the lease
// can expire and another worker can recover the question.
func finishDeskJob(ctx context.Context, tx pgx.Tx, j deskAIJob, reason, text string) error {
	var pendingAt *time.Time
	err := tx.QueryRow(ctx, "DELETE FROM desk_ai_jobs WHERE thread_id=$1 AND seq=$2 AND lease=$3 RETURNING pending_at", j.thread, j.seq, j.lease).Scan(&pendingAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil || reason == "discard" {
		return err
	}
	now := time.Now().Unix()
	if j.deadline <= now {
		reason = "timeout"
	}
	if reason != "" {
		return deskFallback(ctx, tx, j.thread, max(j.seq, j.pending), reason, now)
	}
	if err = deskAnswer(ctx, tx, j.thread, j.seq, max(j.seq, j.pending), text, now, j.intent != ""); err != nil || j.pending == 0 {
		return err
	}
	var body string
	if err = tx.QueryRow(ctx, "SELECT body FROM support_messages WHERE thread_id=$1 AND seq=$2", j.thread, j.pending).Scan(&body); err != nil {
		return err
	}
	if _, err = routeDeskAI(ctx, tx, j.thread, j.pending, body, now); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE desk_ai_jobs SET prior_question=$2,prior_reply=(SELECT max(seq) FROM support_messages WHERE thread_id=$1 AND actor='desk/ai'),burst_start=coalesce($3::timestamptz,burst_start),ready_at=statement_timestamp() WHERE thread_id=$1`, j.thread, j.seq, pendingAt)
	return err
}

func (s *Server) ProcessDeskAI(ctx context.Context) (bool, error) { return s.processDeskAI(ctx, true) }
func (s *Server) processDeskAI(ctx context.Context, immediate bool) (bool, error) {
	var job deskAIJob
	var found, run bool
	err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		var thread string
		now := time.Now().Unix()
		err := tx.QueryRow(ctx, `SELECT t.id FROM support_threads t JOIN desk_ai_jobs j ON j.thread_id=t.id
 WHERE (j.lease_until<=$1 AND ($2 OR j.ready_at<=statement_timestamp())) OR j.deadline<=$1 ORDER BY j.queued_at,j.seq LIMIT 1
 FOR UPDATE OF t SKIP LOCKED`, now, immediate).Scan(&thread)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		var reason string
		job, reason, err = inspectDeskJob(ctx, tx, thread, nil)
		if err != nil || job.thread == "" {
			return err
		}
		found = true
		if reason != "" {
			return finishDeskJob(ctx, tx, job, reason, "")
		}
		job.lease = id()
		_, err = tx.Exec(ctx, `UPDATE desk_ai_jobs SET lease=$2,lease_until=least(deadline,$3) WHERE thread_id=$1`, thread, job.lease, time.Now().Unix()+6)
		run = true
		return err
	})
	if err != nil || !run {
		return found, err
	}
	text, modelErr := s.runDeskInference(ctx, job)
	if ctx.Err() != nil {
		return true, ctx.Err()
	}
	err = pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		if _, e := tx.Exec(ctx, "SELECT 1 FROM support_threads WHERE id=$1 FOR UPDATE", job.thread); e != nil {
			return e
		}
		current, reason, e := inspectDeskJob(ctx, tx, job.thread, &job)
		if e != nil || current.thread == "" {
			return e
		}
		if reason == "" && (current.intent != job.intent || current.settings != job.settings) {
			reason = "policy"
		}
		text = strings.TrimSpace(text)
		if reason == "" {
			switch {
			case errors.Is(modelErr, context.DeadlineExceeded):
				reason = "timeout"
			case job.intent != "" && (modelErr != nil || text == ""):
				reason = "business_error"
			case modelErr != nil || text == "":
				reason = deskFailure(modelErr)
			case job.intent == "" && deskRisk(text) != "":
				reason = "risk"
			}
		}
		return finishDeskJob(ctx, tx, current, reason, text)
	})
	return true, err
}

func (s *Server) runDeskInference(ctx context.Context, j deskAIJob) (string, error) {
	infer, cancel := context.WithDeadline(ctx, time.Unix(j.deadline, 0))
	defer cancel()
	// Extend only our own lease, never the user's deadline. A newer question
	// or manual takeover cancels the old provider call on the next tick.
	go func() {
		tick := time.NewTicker(2 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-infer.Done():
				return
			case <-tick.C:
				now := time.Now().Unix()
				tag, err := s.DB.Exec(infer, `UPDATE desk_ai_jobs SET lease_until=least(deadline,$4::bigint+6)
 WHERE thread_id=$1 AND seq=$2 AND lease=$3 AND lease_until>$4 AND deadline>$4`, j.thread, j.seq, j.lease, now)
				if err != nil || tag.RowsAffected() == 0 {
					cancel()
					return
				}
			}
		}
	}()
	if intent := j.intent; intent != "" {
		return s.businessReply(infer, j.thread, intent)
	}
	return s.deskAnswer(infer, j.agent, j.question, nil, &j)
}

func (s *Server) RunDeskAI(ctx context.Context) {
	var pool sync.WaitGroup
	for range 3 {
		pool.Go(func() {
			for ctx.Err() == nil {
				found, err := s.processDeskAI(ctx, false)
				if err != nil && ctx.Err() == nil {
					log.Printf("desk worker failed (%T)", err)
				}
				if found && err == nil {
					continue
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(time.Second):
				}
			}
		})
	}
	pool.Wait()
}
