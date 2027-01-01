package control

import (
	"net/http"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
)

func (s *Server) deskContextRoutes(m *http.ServeMux) {
	m.HandleFunc("POST /v1/admin/support/{id}/context", s.wrap(s.deskContext, "admin"))
	m.HandleFunc("POST /v1/admin/support/{id}/history", s.wrap(s.deskHistory, "admin"))
}

type deskCustomer struct {
	Environment *deskEnvironment `json:"environment,omitempty"`
	Handoff     string           `json:"handoff,omitempty"`
	Member      bool             `json:"member"`
	Channel     string           `json:"channel"`
	Round       int64            `json:"round"`
	Profile     *deskProfile     `json:"profile,omitempty"`
	Orders      *[]deskOrder     `json:"orders,omitempty"`
}
type deskProfile struct {
	Avatar     []byte `json:"avatar,omitempty"`
	Balance    int64  `json:"balance"`
	Commission int64  `json:"commission"`
	MemberNo   int64  `json:"member_no"`
	Email      string `json:"email"`
	State      string `json:"state"`
	Plan       string `json:"plan"`
	Quota      int64  `json:"quota"`
	Used       int64  `json:"used"`
	Remaining  int64  `json:"remaining"`
	Expires    int64  `json:"expires"`
	Devices    int    `json:"devices"`
	Limit      int    `json:"limit"`
}
type deskOrder struct {
	Number  string `json:"number"`
	Plan    string `json:"plan"`
	Kind    string `json:"kind"`
	State   string `json:"state"`
	Payable int64  `json:"payable"`
	Created int64  `json:"created"`
}

// Lock the thread and actor for both admin reads and live seat assignments. The request
// cannot select an account by ID, email, or an old visitor's identity.
func deskOwner(q *request, tx pgx.Tx, thread string) (deskCustomer, error) {
	var c deskCustomer

	err := tx.QueryRow(q, `SELECT t.account_id IS NOT NULL,t.channel,t.round_no,coalesce((select handoff from support_rounds r where r.thread_id=t.id and r.round_no=t.round_no),'') FROM support_threads t
 JOIN staff s ON s.id=$3 LEFT JOIN notification_duty d ON d.staff_id=s.id
 WHERE t.id=$2 AND s.enabled AND ((s.role='manager' AND $4) OR
 (t.assigned=s.id AND coalesce(d.seat_enabled,true) AND `+liveDeskThread+`)) FOR SHARE OF t,s`, time.Now().Unix(), thread, q.staff.ID, q.staff.HasRole("manager")).Scan(&c.Member, &c.Channel, &c.Round, &c.Handoff)
	if err == pgx.ErrNoRows {
		return c, forbidden
	}
	return c, err
}

func (s *Server) deskContext(q *request) (any, error) {
	thread := q.r.PathValue("id")
	if !shortName.MatchString(thread) || q.decode(&struct{}{}) != nil {
		return nil, bad
	}
	if !q.seatCan("profile") && !q.seatCan("orders") {
		return nil, forbidden
	}
	var c deskCustomer
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		var err error
		c, err = deskOwner(q, tx, thread)
		if err == nil && q.seatCan("profile") {
			err = tx.QueryRow(q, `SELECT (SELECT desk_environment FROM support_messages WHERE thread_id=$1 AND round_no=$2 AND NOT from_staff ORDER BY seq DESC LIMIT 1)`, thread, c.Round).Scan(&c.Environment)
		}
		if err != nil || !c.Member {
			return err
		}
		now := time.Now().Unix()
		if q.seatCan("profile") {
			var p deskProfile
			err = tx.QueryRow(q, `SELECT a.member_no,a.email,a.avatar,a.balance,a.commission,`+memberStateSQL+`,p.name,
 CASE WHEN a.plan_id='未开通' THEN 0 ELSE p.quota+a.bonus_bytes END,a.used,a.expires,
 (SELECT count(*) FROM active_devices WHERE account_id=a.id),p.device_limit
 FROM support_threads t JOIN accounts a ON t.account_id=a.id JOIN account_plans p ON p.account_id=a.id
 WHERE t.id=$1 AND (t.assigned=$2 OR $5) AND t.round_no=$3 AND a.closed_at=0`, thread, q.staff.ID, c.Round, now, q.staff.HasRole("manager")).Scan(
				&p.MemberNo, &p.Email, &p.Avatar, &p.Balance, &p.Commission, &p.State, &p.Plan, &p.Quota, &p.Used, &p.Expires, &p.Devices, &p.Limit)
			if err != nil {
				return err
			}
			p.Remaining = max(0, p.Quota-p.Used)
			c.Profile = &p
		}
		if q.seatCan("orders") {
			rows, err := tx.Query(q, `SELECT CASE WHEN length(coalesce(o.order_no,o.id))>6 THEN right(coalesce(o.order_no,o.id),6) ELSE '' END,
 coalesce(nullif(o.quote->>'plan_name',''),p.name,''),coalesce(nullif(o.quote->>'kind',''),o.quote->>'action','legacy'),
 CASE WHEN o.status='pending' AND o.expires<=$2 THEN 'expired' ELSE o.status END,
 coalesce((o.quote->>'payable')::bigint,0),o.created
 FROM support_threads t JOIN orders o ON o.account_id=t.account_id LEFT JOIN plans p ON p.id=o.quote->>'plan'
 WHERE t.id=$1 ORDER BY o.created DESC,o.id DESC LIMIT 5`, thread, now)
			if err != nil {
				return err
			}
			items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[deskOrder])
			if err != nil {
				return err
			}
			c.Orders = &items
		}
		return nil
	})
	return c, err
}

type deskPastRound struct {
	Round   int64  `json:"round"`
	Channel string `json:"channel"`
	Started int64  `json:"started"`
	Ended   int64  `json:"ended"`
	Count   int64  `json:"count"`
}
type deskPastMessage struct {
	Seq    int64  `json:"seq"`
	Round  int64  `json:"round"`
	Source string `json:"source"`
	Text   string `json:"text"`
	At     int64  `json:"at"`
}

func (s *Server) deskHistory(q *request) (any, error) {
	if !q.seatCan("profile") {
		return nil, forbidden
	}
	thread := q.r.PathValue("id")
	var in struct{ Round, Before int64 }
	if !shortName.MatchString(thread) || q.decode(&in) != nil || in.Round < 0 || in.Before < 0 {
		return nil, bad
	}
	rounds := []deskPastRound{}
	messages := []deskPastMessage{}
	more := false
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		c, err := deskOwner(q, tx, thread)
		if err != nil {
			return err
		}
		if in.Round >= c.Round {
			return bad
		}
		// Group actual transcripts so pre-migration chats remain viewable,
		// without inventing a close timestamp for the legacy round.
		rows, err := tx.Query(q, `SELECT m.round_no,coalesce(r.channel,'legacy'),coalesce(r.started,min(m.created)),coalesce(r.ended,0),count(*)
 FROM support_messages m LEFT JOIN support_rounds r ON r.thread_id=m.thread_id AND r.round_no=m.round_no
 WHERE m.thread_id=$1 AND m.round_no<$2 AND ($3::bigint=0 OR m.round_no<=$3)
 GROUP BY m.round_no,r.channel,r.started,r.ended ORDER BY m.round_no DESC LIMIT 30`, thread, c.Round, in.Round)
		if err != nil {
			return err
		}
		rounds, err = pgx.CollectRows(rows, pgx.RowToStructByPos[deskPastRound])
		if err != nil {
			return err
		}
		if in.Round > 0 && (len(rounds) == 0 || rounds[0].Round != in.Round) {
			return bad
		}
		if len(rounds) == 0 {
			return nil
		}
		in.Round = rounds[0].Round
		rows, err = tx.Query(q, `SELECT seq,round_no,CASE WHEN NOT from_staff THEN 'user' WHEN actor='desk/ai' THEN 'ai'
 WHEN actor='desk/system' THEN 'system' ELSE 'human' END,body,created,file_id IS NOT NULL
 FROM support_messages WHERE thread_id=$1 AND round_no=$2 AND ($3::bigint=0 OR seq<$3) ORDER BY seq DESC LIMIT 31`, thread, in.Round, in.Before)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var item deskPastMessage
			var file bool
			if err = rows.Scan(&item.Seq, &item.Round, &item.Source, &item.Text, &item.At, &file); err != nil {
				return err
			}
			if len(messages) == 30 {
				more = true
				break
			}
			switch {
			case file:
				item.Text = "（历史附件已隐藏）"
			case deskRisk(item.Text) != "":
				item.Text = "（历史敏感信息已隐藏）"
			}
			messages = append(messages, item)
		}
		slices.Reverse(messages)
		return rows.Err()
	})
	return map[string]any{"rounds": rounds, "round": in.Round, "messages": messages, "more": more}, err
}

// Both rows are already locked and the visitor's browser key was verified.
// Invalidate even a leased member job: the combined question is no longer
// the question the model received. Never restart a human's existing SLA.
func linkDeskThreads(q *request, tx pgx.Tx, member, guest string) error {
	now := time.Now().Unix()
	var first, last, since int64
	var handoff bool
	if err := tx.QueryRow(q, `SELECT coalesce(min(first_seq),0),coalesce(max(latest_seq),0),
 coalesce(min(waiting_since),$3::bigint),coalesce(bool_or(to_signal),false) FROM (
 SELECT first_seq,latest_seq,waiting_since,thread_id<>$1 AS to_signal FROM notification_waiting WHERE thread_id IN ($1,$2)
 UNION ALL SELECT j.seq,j.seq,NULL,true FROM desk_ai_jobs j JOIN support_threads t ON j.thread_id=t.id
 WHERE j.thread_id IN ($1,$2) AND j.round_no=t.round_no AND NOT t.closed) pending`, member, guest, now).Scan(&first, &last, &since, &handoff); err != nil {
		return err
	}
	if _, err := tx.Exec(q, "DELETE FROM desk_ai_jobs WHERE thread_id IN ($1,$2)", member, guest); err != nil {
		return err
	}
	if member == guest {
		if _, err := tx.Exec(q, `UPDATE support_threads SET account_id=$1,channel='member',guest_key=NULL,guest_digest=NULL,guest_until=NULL,
 assigned=NULL,ai_active=false,human_only=latest>0 AND NOT closed WHERE id=$2`, q.account, guest); err != nil {
			return err
		}
	} else if err := mergeDeskTranscript(q, tx, member, guest, now); err != nil {
		return err
	}
	if first == 0 {
		return nil
	}
	if _, err := tx.Exec(q, `INSERT INTO notification_waiting(thread_id,first_seq,latest_seq,waiting_since) VALUES($1,$2,$3,$4)
 ON CONFLICT(thread_id) DO UPDATE SET first_seq=excluded.first_seq,latest_seq=excluded.latest_seq,waiting_since=excluded.waiting_since`, member, first, last, since); err != nil {
		return err
	}
	if !handoff {
		return nil
	}
	if _, err := tx.Exec(q, `UPDATE support_threads SET staff_seen=least(staff_seen,$2::bigint-1) WHERE id=$1`, member, first); err != nil {
		return err
	}
	if _, err := tx.Exec(q, `UPDATE support_rounds r SET handoff='linked' FROM support_threads t
 WHERE r.thread_id=t.id AND t.id=$1 AND r.round_no=t.round_no AND r.handoff=''`, member); err != nil {
		return err
	}
	return enqueueConversation(q, tx, member, last, false, "/human", now)
}

// Completed guest rounds go between the member's archive and live round.
// Only two simultaneously open rounds may share a live transcript.
func mergeDeskTranscript(q *request, tx pgx.Tx, member, guest string, now int64) error {
	var mr, gr, ml, gl int64
	var mc, gc, ticketConflict bool
	if err := tx.QueryRow(q, `SELECT m.round_no,g.round_no,m.latest,g.latest,m.closed,g.closed,
 (SELECT count(*)>1 FROM support_tickets WHERE thread_id IN ($1,$2) AND resolved IS NULL)
 FROM support_threads m,support_threads g WHERE m.id=$1 AND g.id=$2`, member, guest).Scan(&mr, &gr, &ml, &gl, &mc, &gc, &ticketConflict); err != nil {
		return err
	}
	if ticketConflict {
		return conflict
	}
	offset := mr
	if !mc {
		offset--
	}
	current := offset + gr
	closed := gc && (mc || ml == 0)
	if gl == 0 {
		current, closed = mr, mc
	} else if gc && !closed {
		current++
	}
	if !mc && current != mr {
		if _, err := tx.Exec(q, "UPDATE support_messages SET round_no=$3 WHERE thread_id=$1 AND round_no=$2", member, mr, current); err != nil {
			return err
		}
		if _, err := tx.Exec(q, "UPDATE support_rounds SET round_no=$3 WHERE thread_id=$1 AND round_no=$2", member, mr, current); err != nil {
			return err
		}
	}
	// The same seat or welcome automation may have used the same key in both
	// threads. Keep stable message and attachment IDs, namespace guest keys.
	if _, err := tx.Exec(q, `UPDATE support_messages SET thread_id=$1,round_no=round_no+$3,op_key='linked/'||$2||'/'||op_key WHERE thread_id=$2`, member, guest, offset); err != nil {
		return err
	}
	if _, err := tx.Exec(q, `INSERT INTO support_rounds AS r(thread_id,round_no,channel,started,first_human,first_ai,ended,seat,handoff,rating)
 SELECT $1,round_no+$3,channel,started,first_human,first_ai,ended,CASE WHEN ended=0 THEN '' ELSE seat END,handoff,rating FROM support_rounds WHERE thread_id=$2
 ON CONFLICT(thread_id,round_no) DO UPDATE SET started=least(r.started,excluded.started),
 first_human=coalesce(least(nullif(r.first_human,0),nullif(excluded.first_human,0)),0),
 first_ai=coalesce(least(nullif(r.first_ai,0),nullif(excluded.first_ai,0)),0)`, member, guest, offset); err != nil {
		return err
	}
	if _, err := tx.Exec(q, `UPDATE support_threads m SET latest=greatest(m.latest,g.latest),round_no=$3,closed=$4,
 channel='member',ai_active=false,human_only=greatest(m.latest,g.latest)>0 AND NOT $4,
 last_seat=coalesce(g.assigned,m.last_seat),moved_at=CASE WHEN g.assigned IS NULL THEN m.moved_at ELSE $5 END
 FROM support_threads g WHERE m.id=$1 AND g.id=$2`, member, guest, current, closed, now); err != nil {
		return err
	}
	if _, err := tx.Exec(q, "UPDATE support_tickets SET thread_id=$1 WHERE thread_id=$2", member, guest); err != nil {
		return err
	}
	if _, err := tx.Exec(q, "UPDATE notification_messages SET visible=false WHERE resource=$1 AND audience='support' AND visible", guest); err != nil {
		return err
	}
	_, err := tx.Exec(q, "DELETE FROM support_threads WHERE id=$1", guest)
	return err
}
