package control

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

func (s *Server) notificationDeskRoutes(m *http.ServeMux) {
	asStaff := func(h reply) reply {
		return func(q *request) (any, error) {
			uid, _, err := s.noticeIdentity(q)
			if err != nil {
				return nil, err
			}
			copy := *q
			copy.account = uid
			return h(&copy)
		}
	}
	m.HandleFunc("GET /v1/admin/inbox/telegram", s.wrap(asStaff(s.telegramStatus), "admin"))
	m.HandleFunc("POST /v1/admin/inbox/telegram/link", s.wrap(asStaff(s.startLink), "admin"))
	m.HandleFunc("POST /v1/admin/inbox/telegram/unlink", s.wrap(asStaff(s.unlinkBot), "admin"))
	m.HandleFunc("GET /v1/admin/inbox", s.wrap(s.noticeFeed, "admin"))
	m.HandleFunc("POST /v1/admin/inbox/list", s.wrap(s.noticeFeed, "admin"))
	m.HandleFunc("POST /v1/admin/inbox/receipt", s.wrap(s.noticeReceipt, "admin"))
	m.HandleFunc("GET /v1/admin/inbox/preferences", s.wrap(s.notificationPreferences, "admin"))
	m.HandleFunc("POST /v1/admin/inbox/preferences", s.wrap(s.notificationPreferences, "admin"))
	m.HandleFunc("POST /v1/support/presence", s.wrap(s.chatPresence, "chat"))
	m.HandleFunc("POST /v1/admin/support/presence", s.wrap(s.chatPresence, "admin"))
	m.HandleFunc("GET /v1/admin/support/duty", s.wrap(s.supportDuty, "admin"))
	m.HandleFunc("POST /v1/admin/support/duty", s.wrap(s.supportDuty, "admin"))
}

type dutyConfig struct {
	Mode       string `json:"mode"`
	Start      int    `json:"start"`
	End        int    `json:"end"`
	AutoAssign bool   `json:"autoAssign"`
	Capacity   int    `json:"capacity"`
	Revision   int64  `json:"revision"`
}

func (s *Server) deskDutyStatus(q *request, uid string, roles []string) (map[string]any, error) {
	var active, enabled, supervisor, foreground, pushable, available, dispatchEnabled bool
	var maximum int
	var capabilities []string
	var v dutyConfig
	err := s.DB.QueryRow(q, `SELECT coalesce(d.mode,'auto'),coalesce(d.start_min,540),coalesce(d.end_min,1080),
 coalesce(d.auto_assign,false),coalesce(d.capacity,5),coalesce(d.revision,0),notification_on_duty(s.id,$2),
 coalesce(d.seat_enabled,true),coalesce(d.max_capacity,50),coalesce(d.supervisor,false),
 notification_foreground(s.id,$2),notification_pushable(s.id,$2),notification_available(s.id,$2),coalesce(d.capabilities,$3::text[]),
 coalesce((p.config->>'autoAssign')::boolean,false)
 FROM staff s LEFT JOIN notification_duty d ON d.staff_id=s.id JOIN desk_policy p ON p.singleton WHERE s.account_id=$1`, uid, time.Now().Unix(), defaultSeatCapabilities).Scan(
		&v.Mode, &v.Start, &v.End, &v.AutoAssign, &v.Capacity, &v.Revision, &active,
		&enabled, &maximum, &supervisor, &foreground, &pushable, &available, &capabilities, &dispatchEnabled)
	if s.BootstrapManagerOnly {
		capabilities = defaultSeatCapabilities
		supervisor = false
	}
	return map[string]any{
		"allowed": enabled && slices.Contains(roles, "support"), "active": active, "settings": v,
		"seat_enabled": enabled, "max_capacity": maximum, "supervisor": supervisor && enabled || q.staff.HasRole("manager"),
		"foreground": foreground, "pushable": pushable, "available": available && dispatchEnabled, "capabilities": capabilities,
		"dispatch_enabled": dispatchEnabled,
	}, err
}

func (s *Server) supportDuty(q *request) (any, error) {
	uid, roles, err := s.noticeIdentity(q)
	if err != nil {
		return nil, err
	}
	if q.r.Method == "GET" {
		return s.deskDutyStatus(q, uid, roles)
	}
	if !slices.Contains(roles, "support") {
		return nil, forbidden
	}
	var v dutyConfig
	if q.decode(&v) != nil || !v.valid() {
		return nil, bad
	}
	return true, pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(q, "INSERT INTO notification_duty(staff_id) VALUES($1) ON CONFLICT DO NOTHING", q.staff.ID); err != nil {
			return err
		}
		res, err := tx.Exec(q, "UPDATE notification_duty SET mode=$2,start_min=$3,end_min=$4,auto_assign=$5,capacity=$6,revision=revision+1 WHERE staff_id=$1 AND revision=$7 AND seat_enabled AND max_capacity>=$6", q.staff.ID, v.Mode, v.Start, v.End, v.AutoAssign, v.Capacity, v.Revision)
		if err != nil {
			return err
		}
		if res.RowsAffected() != 1 {
			return conflict
		}
		return nil
	})
}
func (s *Server) chatPresence(q *request) (any, error) {
	var in struct {
		Thread  string
		Visible bool
	}
	if q.decode(&in) != nil || !shortName.MatchString(in.Thread) {
		return nil, bad
	}
	if !in.Visible {
		_, e := s.DB.Exec(q, "DELETE FROM notification_presence WHERE session_digest=$1 AND thread_id=$2", q.token, in.Thread)
		return true, e
	}
	return true, pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if _, e := threadFor(q, tx, in.Thread); e != nil {
			return e
		}
		uid := q.account
		if q.staff.ID != "" {
			if e := tx.QueryRow(q, "SELECT account_id FROM staff WHERE id=$1", q.staff.ID).Scan(&uid); e != nil {
				return e
			}
		} else if uid == "" {
			uid = "guest/" + in.Thread
		}
		_, e := tx.Exec(q, `INSERT INTO notification_presence VALUES($1,$2,$3,$4)
 ON CONFLICT(session_digest) DO UPDATE SET recipient=excluded.recipient,thread_id=excluded.thread_id,until_at=excluded.until_at`, q.token, in.Thread, uid, time.Now().Unix()+45)
		return e
	})
}

func assignDuty(ctx context.Context, tx pgx.Tx, thread string, now int64) (string, error) {
	policy, err := readDeskPolicy(ctx, tx)
	if err != nil || !policy.AutoAssign {
		return "", err
	}
	return dispatchDeskThread(ctx, tx, thread, "", "自动接待", now)
}
func enqueueConversation(q context.Context, tx pgx.Tx, thread string, seq int64, fromStaff bool, text string, now int64) error {
	var member, seat string
	if err := tx.QueryRow(q, "SELECT coalesce(account_id,''),coalesce(assigned,'') FROM support_threads WHERE id=$1", thread).Scan(&member, &seat); err != nil {
		return err
	}
	if !fromStaff && seat == "" {
		handled, err := routeDeskAI(q, tx, thread, seq, text, now)
		if err != nil || handled {
			return err
		}
	}
	kind, target := "support.reply", member
	if fromStaff {
		if _, err := tx.Exec(q, "DELETE FROM notification_waiting WHERE thread_id=$1", thread); err != nil {
			return err
		}
	} else {
		if _, err := tx.Exec(q, `INSERT INTO notification_waiting(thread_id,first_seq,waiting_since,latest_seq) VALUES($1,$2,$3,$2) ON CONFLICT(thread_id)
 DO UPDATE SET latest_seq=excluded.latest_seq`, thread, seq, now); err != nil {
			return err
		}
		kind, target = "desk.new", ""
		if seat == "" {
			var err error
			seat, err = assignDuty(q, tx, thread, now)
			if err != nil {
				return err
			}
			if seat != "" {
				kind = "desk.assignment"
			} else if strings.Contains(text, "转人工") || strings.Contains(text, "人工客服") || strings.TrimSpace(text) == "/human" {
				kind = "desk.handoff"
			}
		} else {
			kind = "desk.message"
			// Bind the recipient at creation. Reassignment has its own event
			// and must not inherit pending reminders for the previous seat.
			if err := tx.QueryRow(q, "SELECT coalesce(account_id,'') FROM staff WHERE id=$1", seat).Scan(&target); err != nil {
				return err
			}
		}
	}
	if kind != "desk.assignment" && (!fromStaff || member != "") {
		if _, err := tx.Exec(q, `SELECT notify_enqueue($1,$2,$3,jsonb_build_object('resource',$4::text,'seq',$2::text),$5)`, kind, strconv.FormatInt(seq, 10), target, thread, now); err != nil {
			return err
		}
	}
	rule, revision, err := readNoticeRule(q, tx, kind)
	if err != nil {
		return err
	}
	if revision == 0 || (fromStaff && member == "" && rule.Enabled && slices.Contains(rule.Channels, "push")) {
		return enqueuePush(q, tx, seq, thread, fromStaff, now)
	}
	return nil
}
func (s *Server) scanDeskNotices(ctx context.Context, now int64) error {
	policy, err := readDeskPolicy(ctx, s.DB)
	if err != nil {
		return err
	}
	if err = s.dispatchDeskQueue(ctx, now, policy); err != nil {
		return err
	}
	_, err = s.DB.Exec(ctx, `WITH expired AS (DELETE FROM notification_desk_presence WHERE until_at<=$1)
 DELETE FROM notification_presence WHERE until_at<=$1`, now)
	if err != nil {
		return err
	}
	_, err = s.DB.Exec(ctx, `INSERT INTO notification_events(kind,ref,target,fields,created,due)
 SELECT 'desk.follow', t.id||'/'||t.round_no||'/'||t.desk_due,s.account_id,
 jsonb_build_object('resource',t.id,'seq',t.desk_due::text,'round',t.round_no::text),$1,$1
 FROM support_threads t JOIN staff s ON t.assigned=s.id
 WHERE NOT t.closed AND t.desk_progress='follow' AND t.desk_due BETWEEN 1 AND $1 AND s.account_id IS NOT NULL
 AND notification_desk_receiving(s.id,$1)
 AND NOT EXISTS(SELECT FROM notification_events e WHERE e.kind='desk.follow' AND e.ref=t.id||'/'||t.round_no||'/'||t.desk_due AND e.target=s.account_id)
 ORDER BY t.desk_due LIMIT 500 ON CONFLICT DO NOTHING`, now)
	if err != nil {
		return err
	}
	_, err = s.DB.Exec(ctx, `INSERT INTO notification_events(kind,ref,target,fields,created,due)
 SELECT k.kind,w.first_seq::text,'',jsonb_build_object('resource',t.id,'seq',w.first_seq::text,'minutes',((($1::bigint-w.waiting_since)/60)::text)),$1,$1
 FROM notification_waiting w JOIN support_threads t ON t.id=w.thread_id
 CROSS JOIN LATERAL(VALUES ('desk.timeout',$2::bigint),('desk.escalation',$3::bigint),('desk.offline',$4::bigint)) k(kind,after_s)
 WHERE `+liveDeskThread+`
 AND w.waiting_since<=$1::bigint-k.after_s AND
 (k.kind<>'desk.offline' OR NOT EXISTS(SELECT FROM staff s WHERE notification_on_duty(s.id,$1)))
 AND NOT EXISTS(SELECT FROM notification_events e WHERE e.kind=k.kind AND e.ref=w.first_seq::text AND e.target='')
 ORDER BY w.waiting_since LIMIT 1000 ON CONFLICT DO NOTHING`, now, policy.FirstResponseSeconds, policy.EscalationSeconds, policy.OfflineSeconds)
	return err
}

// The foreground signal is not a read receipt. Allow a view to refresh and
// acknowledge a message. If it loses focus or disappears before that, alert
// the recipient on the next pass. Do not defer timeouts or escalations.
func holdConversation(ctx context.Context, tx pgx.Tx, e noticeEvent, now int64) (bool, error) {
	if e.Target == "" || e.Fields["preview"] == "yes" || now-e.Created >= 3600 ||
		(e.Kind != "support.reply" && e.Kind != "desk.message" && e.Kind != "desk.assignment") {
		return false, nil
	}
	var hold bool
	err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM support_threads t
 WHERE id=$1 AND NOT closed AND
 CASE WHEN $2='support.reply' THEN t.account_id=$3 AND t.member_seen<$4::text::bigint
 ELSE t.assigned IN(SELECT id FROM staff WHERE account_id=$3) AND t.staff_seen<$4::text::bigint END
 AND notification_viewing($3,t.id,$5,$2<>'support.reply'))`, e.Fields["resource"], e.Kind, e.Target, e.Fields["seq"], now).Scan(&hold)
	if err != nil || !hold {
		return false, err
	}
	_, err = tx.Exec(ctx, "UPDATE notification_events SET due=$2,outcome='viewing' WHERE id=$1", e.ID, now+10)
	return true, err
}

// The same check runs before fan-out and again for delayed/retried jobs.
// Queues and inboxes only carry references. APNs previews recheck access at send time.
func freshConversation(ctx context.Context, db channelReader, k, uid string, data map[string]string, now int64) (bool, error) {
	if !(strings.HasPrefix(k, "desk.") || k == "support.reply") || data["preview"] == "yes" {
		return true, nil
	}
	var ok bool
	err := db.QueryRow(ctx, `SELECT EXISTS(SELECT FROM support_threads t LEFT JOIN notification_waiting w ON w.thread_id=t.id
 LEFT JOIN staff s ON s.account_id=$2
 WHERE t.id=$5 AND `+reachableDeskThread+`
 AND CASE WHEN $3='support.reply' THEN t.account_id=$2 AND t.member_seen<$4::text::bigint
 WHEN $3='desk.escalation' THEN w.first_seq::text=$4
 WHEN $3='desk.offline' THEN w.first_seq::text=$4 AND NOT EXISTS(SELECT FROM staff u WHERE notification_on_duty(u.id,$1))
 WHEN $3='desk.follow' THEN t.assigned=s.id AND t.desk_progress='follow' AND t.desk_due::text=$4 AND t.round_no::text=$6 AND notification_desk_receiving(s.id,$1)
 WHEN $3 IN ('desk.timeout','desk.new','desk.handoff') AND t.assigned IS DISTINCT FROM s.id
 AND EXISTS(SELECT FROM notification_duty WHERE staff_id=s.id AND mode='busy') THEN false
 WHEN $3='desk.timeout' THEN w.first_seq::text=$4 AND notification_desk_receiving(s.id,$1)
 WHEN $3 IN ('desk.new','desk.handoff') THEN t.assigned IS NULL AND t.staff_seen<$4::text::bigint AND notification_desk_receiving(s.id,$1) AND w.first_seq<=$4::text::bigint
 ELSE t.assigned=s.id AND t.staff_seen<$4::text::bigint AND w.first_seq<=$4::text::bigint AND notification_desk_receiving(s.id,$1) END
 AND ($3 IN ('desk.escalation','desk.offline') OR NOT notification_viewing($2,t.id,$1,$3<>'support.reply')))`,
		now, uid, k, data["seq"], data["resource"], data["round"]).Scan(&ok)
	return ok, err
}
