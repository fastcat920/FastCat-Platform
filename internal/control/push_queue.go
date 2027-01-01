package control

import (
	"context"
	"errors"
	"log"
	"slices"
	"strconv"
	"time"

	"fastcat.local/platform/internal/mobilepush"
	"github.com/jackc/pgx/v5"
)

// Called once for a newly committed chat message, in the chat transaction.
// Replays, imported history and drafts never fan out.
func enqueuePush(ctx context.Context, tx pgx.Tx, seq int64, thread string, fromStaff bool, now int64) error {
	_, err := tx.Exec(ctx, `INSERT INTO push_jobs(seq,binding,due,created)
 SELECT $1,d.binding,$4,$4 FROM push_devices d JOIN support_threads t ON t.id=$2
 WHERE d.enabled AND d.last_seen>$4-2592000::bigint
 AND NOT(d.active_thread=t.id AND d.visible_until>$4)
 AND NOT notification_viewing(CASE WHEN $3 THEN coalesce(t.account_id,'guest/'||t.id) ELSE (SELECT account_id FROM staff WHERE id=d.owner) END,t.id,$4,NOT $3)
 AND ($3 OR NOT EXISTS(SELECT FROM notification_duty nd WHERE nd.staff_id=d.owner
 AND ((nd.mode='busy' AND t.assigned IS DISTINCT FROM d.owner) OR NOT notification_desk_receiving(d.owner,$4))))
 AND NOT EXISTS(SELECT FROM notification_preferences pref WHERE pref.account_id=CASE WHEN $3 THEN t.account_id ELSE (SELECT 'work/'||account_id FROM staff WHERE id=d.owner) END
 AND ((pref.config->'disabled')?'push' OR (pref.config->'muted')?(CASE WHEN $3 THEN 'support.reply' WHEN t.assigned IS NULL THEN 'desk.new' ELSE 'desk.message' END)))
 AND (($3 AND d.channel<>'staff_apns' AND (d.owner=t.id OR (d.platform<>'' AND d.owner=t.account_id)))
  OR (NOT $3 AND d.channel='staff_apns' AND (t.assigned IS NULL OR t.assigned=d.owner)))
 ON CONFLICT DO NOTHING`, seq, thread, fromStaff, now)
	return err
}

type pushJob struct {
	seq                            int64
	assist                         string
	binding, lease, channel, owner string
	created                        int64
	attempts                       int
}

func (s *Server) RunPush(ctx context.Context) {
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	var nextClean int64
	for ctx.Err() == nil {
		now := time.Now().Unix()
		if now >= nextClean {
			if err := s.TrackJob(ctx, "推送队列清理", 3600, func() error { return s.cleanPush(ctx, now) }); err != nil && ctx.Err() == nil {
				log.Printf("push cleanup failed (%T)", err)
			}
			nextClean = now + 3600
		}
		for range 100 {
			ready, err := s.processPush(ctx)
			if err != nil && ctx.Err() == nil {
				log.Printf("push queue failed (%T)", err)
			}
			if err != nil || !ready {
				break
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-s.pushWake:
		case <-tick.C:
		}
	}
}

func (s *Server) cleanPush(ctx context.Context, now int64) error {
	if _, e := s.DB.Exec(ctx, `DELETE FROM push_jobs WHERE created<$1`, now-7*86400); e != nil {
		return e
	}
	_, e := s.DB.Exec(ctx, `DELETE FROM push_devices WHERE last_seen<$1`, now-30*86400)
	return e
}

// Lease a single job atomically across API replicas. A dead worker's lease
// expires after the maximum HTTP timeout. Never hold a transaction over HTTP.
func (s *Server) processPush(ctx context.Context) (bool, error) {
	now := time.Now().Unix()
	j := pushJob{lease: id()}
	var inFlight bool
	e := s.DB.QueryRow(ctx, `WITH wanted AS (
  SELECT seq,binding,(state='sending' AND code='IN_FLIGHT') AS uncertain FROM push_jobs WHERE state IN ('queued','sending') AND due<=$1
  ORDER BY due,seq FOR UPDATE SKIP LOCKED LIMIT 1
 ) UPDATE push_jobs j SET state='sending',lease=$2,due=$3 FROM wanted w
 WHERE j.seq=w.seq AND j.binding=w.binding RETURNING j.seq,j.binding,j.attempts,j.created,w.uncertain,j.assist_grant`,
		now, j.lease, now+60).Scan(&j.seq, &j.binding, &j.attempts, &j.created, &inFlight, &j.assist)
	if errors.Is(e, pgx.ErrNoRows) {
		return false, nil
	}
	if e != nil {
		return false, e
	}
	if inFlight {
		return true, s.finishPush(ctx, j, "failed", "CHECK_PROVIDER", 0, false)
	}
	if now-j.created >= 3600 || j.assist != "" && now-j.created >= 300 {
		return true, s.finishPush(ctx, j, "skipped", "EXPIRED", 0, false)
	}

	if j.assist != "" {
		allowed, err := allowsAssistReminder(ctx, s.DB)
		if err != nil {
			return true, err
		}
		if !allowed {
			return true, s.finishPush(ctx, j, "skipped", "DISABLED", 0, false)
		}
	}
	var sealed []byte
	var recipient, kind string
	var preview bool
	var m mobilepush.Message
	// Re-check the actual session and assignment for every attempt, including
	// retries. A matching installation alone is never sufficient authorization.
	e = s.DB.QueryRow(ctx, `SELECT d.channel,d.owner,d.sealed,d.environment,d.language,t.id,d.platform,d.chat_preview,
 coalesce(CASE WHEN m.from_staff THEN t.account_id ELSE (SELECT account_id FROM staff WHERE id=d.owner) END,''),
 CASE WHEN m.from_staff THEN 'support.reply' WHEN t.assigned IS NULL THEN 'desk.new' ELSE 'desk.message' END
 FROM push_devices d JOIN support_messages m ON m.seq=$1 JOIN support_threads t ON t.id=m.thread_id
 WHERE d.binding=$2 AND d.enabled AND d.last_seen>$3-2592000::bigint AND NOT t.closed AND m.round_no=t.round_no
 AND (($4='' AND NOT notification_viewing(CASE WHEN m.from_staff THEN coalesce(t.account_id,'guest/'||t.id) ELSE (SELECT account_id FROM staff WHERE id=d.owner) END,t.id,$3,NOT m.from_staff))
 OR ($4<>'' AND m.actor='desk/system' AND m.op_key='assist-'||$4||'-'||t.round_no::text AND d.owner=t.account_id
 AND NOT EXISTS(SELECT FROM notification_presence p WHERE p.session_digest=d.session_digest AND p.thread_id=t.id AND p.until_at>$3)
 AND EXISTS(SELECT FROM assist_grants g JOIN assist_endpoints e ON e.target=g.target
 WHERE g.id=$4 AND g.thread_id=t.id AND g.round_no=t.round_no AND g.state='pending' AND g.expires>$3 AND e.login=d.session_digest)))
 AND (m.from_staff OR NOT EXISTS(SELECT FROM notification_duty nd WHERE nd.staff_id=d.owner
 AND ((nd.mode='busy' AND t.assigned IS DISTINCT FROM d.owner) OR NOT notification_desk_receiving(d.owner,$3))))
 AND NOT(d.active_thread=t.id AND d.visible_until>$3)
 AND (
  (d.channel='staff_apns' AND NOT m.from_staff AND m.seq>t.staff_seen AND (t.assigned IS NULL OR t.assigned=d.owner)
    AND EXISTS(SELECT FROM staff_sessions x JOIN staff a ON a.id=x.staff_id
      WHERE a.id=d.owner AND x.digest=d.session_digest AND x.expires>$3 AND a.enabled
       AND (a.role IN ('manager','support') OR 'support'=ANY(a.extra_roles))))
  OR (d.channel<>'staff_apns' AND m.from_staff AND ($4<>'' OR m.seq>t.member_seen) AND (t.id=d.owner OR (d.platform<>'' AND t.account_id=d.owner)) AND (
    (t.guest_digest=d.session_digest AND t.guest_until>$3)
    OR EXISTS(SELECT FROM sessions x JOIN devices u ON u.id=x.device_id JOIN accounts a ON a.id=u.account_id
      WHERE a.id=t.account_id AND x.digest=d.session_digest AND x.expires>$3 AND NOT x.revoked AND NOT u.revoked AND NOT a.suspended)
    OR EXISTS(SELECT FROM web_sessions w JOIN accounts a ON a.id=w.account_id
      WHERE a.id=t.account_id AND w.digest=d.session_digest AND w.expires>$3 AND NOT a.suspended)
  )))`, j.seq, j.binding, now, j.assist).Scan(&j.channel, &j.owner, &sealed, &m.Environment, &m.Language, &m.Thread, &m.Platform, &preview, &recipient, &kind)
	if errors.Is(e, pgx.ErrNoRows) {
		return true, s.finishPush(ctx, j, "skipped", "STALE", 0, false)
	}
	if e != nil {
		return true, e
	}
	m.Support = true
	if recipient != "" {
		p, _, err := noticePrefs(ctx, s.DB, preferenceOwner(recipient, noticeCatalog[kind].Audience))
		if err != nil {
			return true, err
		}
		m.Silent = !p.audible(kind)
		if slices.Contains(p.Disabled, "push") || slices.Contains(p.Muted, kind) {
			return true, s.finishPush(ctx, j, "skipped", "MUTED", 0, false)
		}
		if due := quietUntil(now, p.QuietStart, p.QuietEnd, p.Offset); due > now {
			return true, s.finishPush(ctx, j, "queued", "QUIET_HOURS", min(due, j.created+3600), false)
		}
	}
	v, c, e := s.pushChannel(ctx, j.channel)
	if e != nil {
		return true, e
	}
	if !v.Configured {
		if !v.Enabled {
			return true, s.finishPush(ctx, j, "skipped", "DISABLED", 0, false)
		}
		return true, s.finishPush(ctx, j, "queued", "UNCONFIGURED", now+60, false)
	}
	token, e := s.pushCipher().Open(nil, nil, sealed, []byte("device/"+j.binding))
	if e != nil {
		return true, s.finishPush(ctx, j, "failed", "INVALID_BINDING", 0, true)
	}
	m.Token = string(token)
	m.ID = strconv.FormatInt(j.seq, 10)
	var inbox, chat int
	switch {
	case j.channel == mobilepush.StaffAPNs:
		chat, e = s.pushUnread(ctx, j.owner, true)
	case recipient == "":
		chat, e = s.pushUnread(ctx, m.Thread, false)
	default:
		inbox, chat, e = s.memberDeviceUnread(ctx, recipient, j.binding, "", now)
	}
	if e != nil {
		return true, e
	}
	if chat == 0 && j.assist == "" {
		return true, s.finishPush(ctx, j, "skipped", "READ", 0, false)
	}
	m.Unread = inbox + chat
	if j.channel == mobilepush.StaffAPNs {
		// An unassigned ticket may trigger a notification without being mine.
		m.Unread, e = s.staffDeviceUnread(ctx, recipient, j.binding, now)
		if e != nil {
			return true, e
		}
	}
	if j.assist != "" {
		m.Expires = j.created + 300
		m.Assist = true
	} else if preview {
		m.Chat, e = s.chatPushAlert(ctx, j.binding, m.Thread, j.seq, now, m.Language)
		if e != nil {
			return true, e
		}
	}
	mark, err := s.DB.Exec(ctx, "UPDATE push_jobs SET code='IN_FLIGHT' WHERE seq=$1 AND binding=$2 AND lease=$3 AND state='sending'", j.seq, j.binding, j.lease)
	if err != nil || mark.RowsAffected() != 1 {
		return true, err
	}
	result := s.Push.Send(ctx, j.channel, c, m)
	j.attempts++
	if result.Unconfirmed {
		return true, s.finishPush(ctx, j, "failed", "CHECK_PROVIDER", 0, false)
	}
	if result.Accepted {
		return true, s.finishPush(ctx, j, "sent", result.Code, 0, false)
	}
	if result.Permanent || j.attempts >= 5 {
		return true, s.finishPush(ctx, j, "failed", result.Code, 0, result.Retire)
	}
	due := time.Now().Unix() + int64(max(5<<(j.attempts-1), result.RetryAfter))
	return true, s.finishPush(ctx, j, "queued", result.Code, min(due, j.created+3600), false)
}

func (s *Server) finishPush(ctx context.Context, j pushJob, state, code string, due int64, retire bool) error {
	_, e := s.DB.Exec(ctx, `WITH finished AS (
  UPDATE push_jobs SET state=$4,code=$5,due=$6,attempts=$7,lease=NULL WHERE seq=$1 AND binding=$2 AND lease=$3
  RETURNING binding
 ) UPDATE push_devices SET enabled=false WHERE $8 AND binding IN(SELECT binding FROM finished)`,
		j.seq, j.binding, j.lease, state, code, due, j.attempts, retire)
	return e
}
