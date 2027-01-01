package control

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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
 SELECT t.human_only,coalesce(r.desk_note,'') AS desk_note,t.desk_subject,t.desk_priority,t.desk_due,t.desk_progress,t.desk_revision,t.id,t.account_id,t.latest,t.member_seen,t.staff_seen,t.round_no,t.channel,t.closed,t.assigned,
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
 (lower(s.email)=lower($4) OR ($7 AND (strpos(lower(s.desk_subject),lower($4))>0 OR EXISTS (
 SELECT 1 FROM support_messages h WHERE h.thread_id=s.id AND h.round_no=s.round_no AND h.actor<>'desk/system' AND strpos(lower(h.body),lower($4))>0))) OR s.member_no::text=regexp_replace($4,'^#',''))))
 ) `

// Column order follows readThread. Neither list nor preview needs any
// diagnostic authorizations, refresh tokens, or device session information.
const deskQueueFields = `SELECT 0::bigint,v.id,v.member,coalesce(v.email,''),coalesce(v.responsible,''),coalesce(f.name,''),v.closed,v.latest,
 v.member_seen,v.staff_seen,v.unread,0::bigint,0::bigint,''::text,''::text,v.round_no,v.channel,v.state,coalesce(v.waiting_since,0),0,false,v.desk_subject,v.desk_priority,v.desk_due,v.desk_progress,v.desk_revision,v.desk_note, (SELECT avatar FROM accounts WHERE id=v.account_id)
 FROM narrowed v LEFT JOIN staff f ON f.id=v.responsible `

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
	Versions map[string]string `json:"versions,omitempty"`
	Order    []string          `json:"order,omitempty"`
	Items    []api.Thread      `json:"items"`
	Total    int64             `json:"total"`
	Counts   map[string]int64  `json:"counts"`
}

func (s *Server) searchDeskQueue(q *request) (any, error) {
	var filter struct {
		Known   map[string]string `json:"known"`
		View    string            `json:"view"`
		Scope   string            `json:"scope"`
		Status  string            `json:"status"`
		Filters []string          `json:"filters"`
		Since   int64             `json:"since"`
		Until   int64             `json:"until"`
		Owner   string            `json:"owner"`
		Query   string            `json:"q"`
		Offset  int               `json:"offset"`
		Limit   int               `json:"limit"`
	}
	if q.decode(&filter) != nil || len(filter.Known) > 100 || len(filter.Query) > 320 || strings.ContainsRune(filter.Query, 0) || filter.Offset < 0 || filter.Limit < 0 || filter.Limit > 100 {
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
	scopeSQL := deskQueueScope
	views := deskQueueViews
	if filter.Scope != "" {
		views = map[string]string{"mine": "v.own", "waiting": "v.state='waiting'", "ai": "v.state='ai'", "all": "true"}
		if filter.Scope == "all" && !supervisor || filter.Owner != "" && !supervisor {
			return nil, forbidden
		}
		predicate, ok = views[filter.Scope]
		if !ok || len(filter.Filters) > 16 || len(filter.Owner) > 128 {
			return nil, bad
		}
		filter.View = filter.Scope
		conditions := map[string]string{
			"open": "NOT closed", "closed": "closed", "any": "true",
			"awaiting": "state IN ('human','waiting') AND waiting_since IS NOT NULL", "replied": "state='human' AND waiting_since IS NULL",
			"unread": "NOT closed AND unread>0", "overdue": "overdue", "urgent": "desk_priority=3", "important": "desk_priority=2", "normal": "desk_priority=1", "low": "desk_priority=0",
			"member": "member", "guest": "NOT member", "web": "channel='guest'", "account": "channel='member'", "client": "channel='client'",
			"active": "state='human' AND desk_progress='active'", "follow": "state='human' AND desk_progress='follow'", "customer": "state='human' AND desk_progress='customer'", "resolved": "state='human' AND desk_progress='resolved'",
			"handoff": "state='waiting' AND human_only",
		}
		if filter.Status == "" {
			filter.Status = "open"
		}
		if !slices.Contains([]string{"open", "closed", "any"}, filter.Status) {
			return nil, bad
		}
		if filter.Since < 0 || filter.Until < 0 || filter.Until > 0 && filter.Since >= filter.Until {
			return nil, bad
		}
		scopeSQL += `, narrowed AS (SELECT * FROM visible WHERE ($8::bigint=0 OR latest>=$8) AND ($9::bigint=0 OR latest<$9) AND ($10::text='' OR responsible=$10)`
		for _, key := range append(filter.Filters, filter.Status) {
			clause, valid := conditions[key]
			if !valid {
				return nil, bad
			}
			scopeSQL += " AND (" + clause + ")"
		}
		scopeSQL += ") "
	} else {
		scopeSQL += `, narrowed AS (SELECT * FROM visible WHERE $8::bigint=0 AND $9::bigint=0 AND $10::text='') `
	}
	var result deskQueueResult
	err := pgx.BeginTxFunc(q, s.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		policy, e := readDeskPolicy(q, tx)
		if e != nil {
			return e
		}
		now := time.Now().Unix()
		args := []any{now, supervisor, q.staff.ID, strings.TrimSpace(filter.Query), q.seatCan("profile"), now - policy.FirstResponseSeconds, filter.Scope != "", filter.Since, filter.Until, filter.Owner}
		// Only server-owned filter expressions enter SQL. Stable key ordering
		// keeps the two prepared statements reusable across page requests.
		// The badge always covers this seat's active chats, independent of search.
		counts := []string{"'mine_unread',(SELECT count(*) FROM support_messages m JOIN source s ON s.id=m.thread_id AND s.round_no=m.round_no WHERE s.assigned=$3 AND NOT s.closed AND NOT m.from_staff AND m.seq>s.staff_seen)"}
		for _, key := range []string{"follow", "customer", "resolved", "urgent", "open", "waiting", "mine", "ai", "overdue", "closed", "unread", "guest", "member", "all"} {
			if views[key] != "" && (key != "all" || supervisor) {
				counts = append(counts, "'"+key+"',count(*) FILTER (WHERE "+views[key]+")")
			}
		}
		// Only fingerprint replies this seat can insert. Never include another
		// operator's private library or drafts in the invalidation signal.
		counts = append(counts, `'reply_version',(SELECT hashtext(coalesce(string_agg(id||':'||revision::text,',' ORDER BY id),''))
		 FROM articles WHERE kind='reply' AND published AND NOT ann_deleted AND starts<=extract(epoch FROM now())
		 AND (private_owner='' OR private_owner=$3)), 'reply_categories',(SELECT count(*) FROM support_reply_categories)`)
		if e = tx.QueryRow(q, scopeSQL+"SELECT jsonb_build_object("+strings.Join(counts, ",")+") FROM narrowed v", args...).Scan(&result.Counts); e != nil {
			return e
		}
		result.Total = result.Counts[filter.View]
		rows, e := tx.Query(q, scopeSQL+deskQueueFields+" WHERE "+predicate+`
 ORDER BY CASE WHEN v.desk_priority=3 THEN 0 WHEN v.overdue OR (v.desk_due>0 AND v.desk_due<=$1) THEN 1 WHEN v.state='waiting' THEN 2 WHEN v.own AND v.unread>0 THEN 3 ELSE 4 END,v.desk_priority DESC,
 CASE WHEN v.state='waiting' OR v.overdue THEN coalesce(v.waiting_since,v.latest) END,
 v.latest DESC,v.id LIMIT $11 OFFSET $12`, append(args, filter.Limit, filter.Offset)...)
		if e != nil {
			return e
		}
		result.Items, e = pgx.CollectRows(rows, func(row pgx.CollectableRow) (api.Thread, error) { return deskQueueRow(row, q) })
		if e != nil || len(result.Items) == 0 {
			return e
		}
		byID := map[string]*api.Thread{}
		ids := make([]string, 0, len(result.Items))
		for i := range result.Items {
			t := &result.Items[i]
			byID[t.ID] = t
			ids = append(ids, t.ID)
			t.Awaiting = (t.State == "waiting" || t.State == "human") && t.WaitingSince > 0
			t.Overdue = t.Awaiting && t.WaitingSince <= now-policy.FirstResponseSeconds
		}
		last, e := tx.Query(q, `SELECT t.id,m.actor,m.from_staff,m.body,m.file_id IS NOT NULL FROM support_threads t CROSS JOIN LATERAL
   (SELECT actor,from_staff,body,file_id FROM support_messages WHERE thread_id=t.id AND round_no=t.round_no AND actor<>'desk/system' ORDER BY seq DESC LIMIT 1) m WHERE t.id=ANY($1)`, ids)
		if e != nil {
			return e
		}
		defer last.Close()
		for last.Next() {
			var id, actor, body string
			var staff, file bool
			if e = last.Scan(&id, &actor, &staff, &body, &file); e != nil {
				return e
			}
			t := byID[id]
			switch {
			case file:
				body = "[附件]"
			case deskRisk(body) == "requested":
				body = "[请求人工]"
			case deskRisk(body) != "":
				body = "[敏感内容已隐藏]"
			}
			if staff {
				prefix := "客服："
				if actor == "desk/ai" {
					prefix = "AI："
				} else if actor == q.staff.ID {
					prefix = "我："
				}
				body = prefix + body
			}
			chars := []rune(strings.Join(strings.Fields(body), " "))
			t.Preview = string(chars[:min(len(chars), 80)])
		}
		return last.Err()
	})
	// Diff only the final visibility-filtered projection. Order is authoritative
	// even when all rows disappeared or changed positions.
	if err == nil && filter.Known != nil {
		changed := make([]api.Thread, 0)
		result.Versions = make(map[string]string)
		for _, row := range result.Items {
			raw, e := json.Marshal(row)
			if e != nil {
				return nil, e
			}
			hash := sha256.Sum256(raw)
			version := hex.EncodeToString(hash[:16])
			result.Order = append(result.Order, row.ID)
			result.Versions[row.ID] = version
			if filter.Known[row.ID] != version {
				changed = append(changed, row)
			}
		}
		result.Items = changed
	}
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
		page.Thread, e = deskQueueRow(tx.QueryRow(q, deskQueueScope+", narrowed AS (SELECT * FROM visible) "+deskQueueFields+" WHERE v.id=$4",
			time.Now().Unix(), q.supervisor || q.staff.HasRole("manager"), q.staff.ID, thread, false, int64(0), false), q)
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
		Note                 *string
		Priority             *int
		Due, Round, Revision int64
	}
	if q.decode(&v) != nil || (v.Note != nil && (len([]rune(*v.Note)) > 500 || strings.ContainsRune(*v.Note, 0))) || v.Priority == nil || *v.Priority < 0 || *v.Priority > 3 || v.Round < 1 || v.Revision < 1 || len([]rune(v.Subject)) > 80 || strings.ContainsAny(v.Subject, "\r\n\x00") {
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
	tx, e := s.DB.Begin(q)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback(q)
	tag, e := tx.Exec(q, `UPDATE support_threads SET desk_subject=$1,desk_priority=$2,desk_progress=$3,desk_due=$4,desk_revision=desk_revision+1
 WHERE id=$5 AND assigned=$6 AND NOT closed AND round_no=$7 AND desk_revision=$8`, strings.TrimSpace(v.Subject), *v.Priority, v.Progress, v.Due, q.r.PathValue("id"), q.staff.ID, v.Round, v.Revision)
	if e != nil {
		return nil, e
	}
	if tag.RowsAffected() != 1 {
		return nil, conflict
	}
	if v.Note != nil {
		changed, err := tx.Exec(q, "UPDATE support_rounds SET desk_note=$1 WHERE thread_id=$2 AND round_no=$3", strings.TrimSpace(*v.Note), q.r.PathValue("id"), v.Round)
		if err != nil {
			return nil, err
		}
		if changed.RowsAffected() == 0 && *v.Note != "" {
			return nil, conflict
		}
	}
	return api.Result{OK: true}, tx.Commit(q)
}
