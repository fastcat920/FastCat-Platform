package control

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
)

func (s *Server) deskQueueRoutes(m *http.ServeMux) {
	m.HandleFunc("POST /v1/admin/support/{id}/case", s.wrap(s.editCase, "admin"))
	m.HandleFunc("POST /v1/admin/support/queue", s.wrap(s.searchDeskQueue, "admin"))
	m.HandleFunc("POST /v1/admin/support/{id}/preview", s.wrap(s.previewDeskThread, "admin"))
}

// Use one visibility boundary for counts, items and previews. The current
// round owns an archived chat; serving an older round grants no access.
// Legacy conversations without a round snapshot fall back to the last
// human author only when no more authoritative seat identifier exists.
const deskQueueScope = `WITH source AS (
 SELECT t.desk_subject,t.desk_priority,t.desk_due,t.desk_progress,t.desk_revision,t.id,t.account_id,t.latest,t.member_seen,t.staff_seen,t.round_no,t.channel,t.closed,t.assigned,
 a.email,a.member_no,w.waiting_since,
 CASE WHEN t.closed THEN coalesce(nullif(r.seat,''),nullif(t.last_seat,''),(
 SELECT m.actor FROM support_messages m WHERE m.thread_id=t.id AND m.round_no=t.round_no
 AND m.from_staff AND m.actor NOT IN ('desk/system','desk/ai') ORDER BY m.seq DESC LIMIT 1))
 ELSE t.assigned END AS responsible,
 CASE WHEN t.closed THEN 'closed' WHEN t.assigned IS NOT NULL THEN 'human'
 WHEN t.ai_active THEN 'ai' ELSE 'waiting' END AS state
 FROM support_threads t LEFT JOIN accounts a ON a.id=t.account_id
 LEFT JOIN support_rounds r ON r.thread_id=t.id AND r.round_no=t.round_no
 LEFT JOIN notification_waiting w ON w.thread_id=t.id
 WHERE t.latest>0 AND ((t.account_id IS NULL AND (t.closed OR t.guest_until>$1))
 OR (a.id IS NOT NULL AND NOT a.suspended AND a.closed_at=0))
 ), visible AS (
 SELECT s.*, s.account_id IS NOT NULL AS member,coalesce(s.responsible=$3,false) AS own,
 (s.state IN ('waiting','human') AND s.waiting_since<=$6) AS overdue,
 (SELECT count(*) FROM support_messages m WHERE m.thread_id=s.id AND m.round_no=s.round_no
  AND NOT m.from_staff AND m.seq>s.staff_seen) AS unread
 FROM source s
 WHERE ($2::boolean OR s.responsible=$3 OR (NOT s.closed AND s.assigned IS NULL))
 AND ($4::text='' OR s.id=$4 OR (length($4)=6 AND left(s.id,6)=$4)
 OR ($5::boolean AND ($2 OR s.responsible=$3) AND
 (lower(s.email)=lower($4) OR s.member_no::text=regexp_replace($4,'^#',''))))
 ) `

// Column order follows readThread. Neither list nor preview needs any
// diagnostic authorizations, refresh tokens, or device session information.
const deskQueueFields = `SELECT v.id,v.member,coalesce(v.email,''),coalesce(v.responsible,''),coalesce(f.name,''),v.closed,v.latest,
 v.member_seen,v.staff_seen,v.unread,0::bigint,0::bigint,''::text,''::text,v.round_no,v.channel,v.state,coalesce(v.waiting_since,0),0,false,v.desk_subject,v.desk_priority,v.desk_due,v.desk_progress,v.desk_revision
 FROM visible v LEFT JOIN staff f ON f.id=v.responsible `

var deskQueueViews = map[string]string{
	"open":     "NOT v.closed",
	"follow":   "v.state='human' AND v.desk_progress='follow'",
	"customer": "v.state='human' AND v.desk_progress='customer'",
	"resolved": "v.state='human' AND v.desk_progress='resolved'",
	"urgent":   "NOT v.closed AND v.desk_priority=3",
	"waiting":  "v.state='waiting'",
	"mine":     "v.state='human' AND v.own",
	"ai":       "v.state='ai'",
	"overdue":  "v.overdue",
	"closed":   "v.closed",
	"unread":   "NOT v.closed AND v.unread>0",
	"guest":    "NOT v.closed AND NOT v.member",
	"member":   "NOT v.closed AND v.member",
	"all":      "true",
}

func deskQueueRow(r pgx.Row, q *request) (api.Thread, error) {
	v, err := readThread(r, q)
	if v.Closed {
		// Keep historical ownership separate from a live assignment.
		v.Mine = false
		v.Assigned = false
	}
	return v, err
}

type deskQueueResult struct {
	Items  []api.Thread     `json:"items"`
	Total  int64            `json:"total"`
	Counts map[string]int64 `json:"counts"`
}

func (s *Server) searchDeskQueue(q *request) (any, error) {
	var filter struct {
		View   string `json:"view"`
		Query  string `json:"q"`
		Offset int    `json:"offset"`
		Limit  int    `json:"limit"`
	}
	if q.decode(&filter) != nil || len(filter.Query) > 320 || strings.ContainsRune(filter.Query, 0) || filter.Offset < 0 || filter.Limit < 0 || filter.Limit > 100 {
		return nil, bad
	}
	if filter.View == "" {
		filter.View = "open"
	}
	if filter.Limit == 0 {
		filter.Limit = 40
	}
	predicate, ok := deskQueueViews[filter.View]
	if !ok {
		return nil, bad
	}
	supervisor := q.supervisor || q.staff.HasRole("manager")
	if filter.View == "all" && !supervisor {
		return nil, forbidden
	}
	var result deskQueueResult
	err := pgx.BeginTxFunc(q, s.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		policy, e := readDeskPolicy(q, tx)
		if e != nil {
			return e
		}
		now := time.Now().Unix()
		args := []any{now, supervisor, q.staff.ID, strings.TrimSpace(filter.Query), q.seatCan("profile"), now - policy.FirstResponseSeconds}
		// Only server-owned filter expressions enter SQL. Stable key ordering
		// keeps the two prepared statements reusable across page requests.
		var counts []string
		for _, key := range []string{"follow", "customer", "resolved", "urgent", "open", "waiting", "mine", "ai", "overdue", "closed", "unread", "guest", "member", "all"} {
			if key != "all" || supervisor {
				counts = append(counts, "'"+key+"',count(*) FILTER (WHERE "+deskQueueViews[key]+")")
			}
		}
		if e = tx.QueryRow(q, deskQueueScope+"SELECT jsonb_build_object("+strings.Join(counts, ",")+") FROM visible v", args...).Scan(&result.Counts); e != nil {
			return e
		}
		result.Total = result.Counts[filter.View]
		rows, e := tx.Query(q, deskQueueScope+deskQueueFields+" WHERE "+predicate+`
 ORDER BY CASE WHEN v.desk_priority=3 THEN 0 WHEN v.overdue OR (v.desk_due>0 AND v.desk_due<=$1) THEN 1 WHEN v.state='waiting' THEN 2 WHEN v.own AND v.unread>0 THEN 3 ELSE 4 END,v.desk_priority DESC,
 CASE WHEN v.state='waiting' OR v.overdue THEN coalesce(v.waiting_since,v.latest) END,
 v.latest DESC,v.id LIMIT $7 OFFSET $8`, append(args, filter.Limit, filter.Offset)...)
		if e != nil {
			return e
		}
		result.Items, e = pgx.CollectRows(rows, func(row pgx.CollectableRow) (api.Thread, error) { return deskQueueRow(row, q) })
		return e
	})
	return result, err
}

func (s *Server) previewDeskThread(q *request) (any, error) {
	thread := q.r.PathValue("id")
	if !shortName.MatchString(thread) || (len(q.raw) > 0 && q.decode(&struct{}{}) != nil) {
		return nil, bad
	}
	var page api.ChatPage
	err := pgx.BeginTxFunc(q, s.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var e error
		page.Thread, e = deskQueueRow(tx.QueryRow(q, deskQueueScope+deskQueueFields+" WHERE v.id=$4",
			time.Now().Unix(), q.supervisor || q.staff.HasRole("manager"), q.staff.ID, thread, false, int64(0)), q)
		if errors.Is(e, pgx.ErrNoRows) {
			return forbidden
		}
		if e != nil {
			return e
		}
		rows, e := tx.Query(q, "SELECT "+messageFields+" FROM support_messages WHERE thread_id=$1 AND round_no=$2 ORDER BY seq DESC LIMIT 9", thread, page.Thread.Round)
		if e != nil {
			return e
		}
		page.Messages, e = pgx.CollectRows(rows, pgx.RowToStructByPos[api.ChatMessage])
		if e != nil {
			return e
		}
		if len(page.Messages) > 8 {
			page.More = true
			page.Messages = page.Messages[:8]
		}
		slices.Reverse(page.Messages)
		for i := range page.Messages {
			m := &page.Messages[i]
			m.Actor = ""
			if !page.Thread.Mine {
				switch m.Source {
				case "human":
					m.Name = "客服"
				case "user":
					m.Name = "用户"
				}
				switch deskRisk(m.Text) {
				case "":
				case "requested":
					m.Text = "（请求人工接待）"
				default:
					m.Text = "（敏感内容已隐藏）"
				}
			}
			if m.File != "" {
				m.File = ""
				m.Text = "（附件已隐藏）"
			}
		}
		return nil
	})
	return page, err
}

func (s *Server) editCase(q *request) (any, error) {
	var v struct {
		Subject, Progress    string
		Priority             *int
		Due, Round, Revision int64
	}
	if q.decode(&v) != nil || v.Priority == nil || *v.Priority < 0 || *v.Priority > 3 || v.Round < 1 || v.Revision < 1 || len([]rune(v.Subject)) > 80 || strings.ContainsAny(v.Subject, "\r\n\x00") {
		return nil, bad
	}
	if !slices.Contains([]string{"active", "customer", "follow", "resolved"}, v.Progress) {
		return nil, bad
	}
	if v.Progress == "follow" {
		if v.Due <= time.Now().Unix() || v.Due > time.Now().AddDate(1, 0, 0).Unix() {
			return nil, bad
		}
	} else {
		v.Due = 0
	}
	tag, e := s.DB.Exec(q, `UPDATE support_threads SET desk_subject=$1,desk_priority=$2,desk_progress=$3,desk_due=$4,desk_revision=desk_revision+1
 WHERE id=$5 AND assigned=$6 AND NOT closed AND round_no=$7 AND desk_revision=$8`, strings.TrimSpace(v.Subject), *v.Priority, v.Progress, v.Due, q.r.PathValue("id"), q.staff.ID, v.Round, v.Revision)
	if e != nil {
		return nil, e
	}
	if tag.RowsAffected() != 1 {
		return nil, conflict
	}
	return api.Result{OK: true}, nil
}
