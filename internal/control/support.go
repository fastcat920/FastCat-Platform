package control

import (
	_ "embed"
	"errors"
	"fastcat.local/platform/internal/media"

	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
)

//go:embed support.sql
var supportSchema string

func (s *Server) supportRoutes(m *http.ServeMux) {
	s.assistantRoutes(m)
	m.HandleFunc("POST /v1/support/guest", s.wrap(s.guest, "login"))
	m.HandleFunc("POST /v1/support/link", s.wrap(s.linkThread, "user"))
	m.HandleFunc("POST /v1/support/open", s.wrap(s.openThread, "chat"))
	m.HandleFunc("GET /v1/support/status", s.wrap(s.threadStatus, "chat"))
	m.HandleFunc("POST /v1/support/consent", s.wrap(s.consent, "user"))
	m.HandleFunc("POST /v1/support/refreshed", s.wrap(s.refreshed, "device"))
	for prefix, scope := range map[string]string{"/v1/support/": "chat", "/v1/admin/support/": "admin"} {
		m.HandleFunc("POST "+prefix+"messages", s.wrap(s.messages, scope))
		m.HandleFunc("POST "+prefix+"send", s.wrap(s.sendMessage, scope))
		m.HandleFunc("POST "+prefix+"read", s.wrap(s.readMessages, scope))
		m.HandleFunc("GET "+prefix+"files/{id}", s.wrap(s.photo, scope))
	}
	m.HandleFunc("POST /v1/admin/support/draft", s.wrap(s.draft, "admin"))
	m.HandleFunc("GET /v1/admin/support", s.wrap(s.queue, "admin"))
	for _, op := range []string{"claim", "close", "release", "diagnose", "refresh"} {
		m.HandleFunc("POST /v1/admin/support/{id}/"+op, s.wrap(func(q *request) (any, error) { return s.operateChat(q, op) }, "admin"))
	}
}

func (s *Server) guest(q *request) (any, error) {
	var v struct {
		Public []byte `json:"public_key"`
	}
	if q.decode(&v) != nil {
		return nil, bad
	}
	if e := s.proof(q, v.Public, ""); e != nil {
		return nil, e
	}
	r := api.Session{Token: id(), Expires: time.Now().Unix() + 7200}
	_, e := s.DB.Exec(q, "INSERT INTO support_threads(id,guest_digest,guest_key,guest_until) VALUES($1,$2,$3,$4)", id(), api.Hash([]byte(r.Token)), v.Public, r.Expires)
	return r, e
}

// The same browser has to prove possession of the guest key after login.
// An email pasted in a conversation can never establish this association.
func (s *Server) linkThread(q *request) (any, error) {
	var v api.Code
	if q.decode(&v) != nil || len(v.Code) != 48 {
		return nil, bad
	}
	var result api.Thread
	e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if e := lockAccount(q, tx, q.account); e != nil {
			return e
		}
		var guest string
		if e := tx.QueryRow(q, "SELECT id FROM support_threads WHERE guest_digest=$1 AND guest_key=$2 AND guest_until>$3 FOR UPDATE", api.Hash([]byte(v.Code)), q.key, time.Now().Unix()).Scan(&guest); e != nil {
			if errors.Is(e, pgx.ErrNoRows) {
				return forbidden
			}
			return e
		}
		var member string
		e := tx.QueryRow(q, "SELECT id FROM support_threads WHERE account_id=$1 FOR UPDATE", q.account).Scan(&member)
		switch {
		case errors.Is(e, pgx.ErrNoRows):
			member = guest
			_, e = tx.Exec(q, "UPDATE support_threads SET account_id=$1,guest_key=NULL,guest_digest=NULL,guest_until=NULL,assigned=NULL,closed=false WHERE id=$2", q.account, guest)
		case e == nil:
			// Merging never lets the guest's old seat read the member's history.
			if _, e = tx.Exec(q, "UPDATE support_messages SET thread_id=$1 WHERE thread_id=$2", member, guest); e != nil {
				return e
			}
			if _, e = tx.Exec(q, "UPDATE support_threads SET latest=GREATEST(latest,(SELECT latest FROM support_threads WHERE id=$2)),closed=false WHERE id=$1", member, guest); e != nil {
				return e
			}
			_, e = tx.Exec(q, "DELETE FROM support_threads WHERE id=$1", guest)
		}
		if e != nil {
			return e
		}
		result, e = threadFor(q, tx, member)
		return e
	})
	return result, e
}

const threadSQL = `SELECT t.id,t.account_id IS NOT NULL,coalesce(a.email,''),coalesce(t.assigned,''),coalesce(f.name,''),t.closed,t.latest,
 t.member_seen,t.staff_seen,
 (SELECT count(*) FROM support_messages m WHERE m.thread_id=t.id AND m.from_staff<>$1 AND m.seq>CASE WHEN $1 THEN t.staff_seen ELSE t.member_seen END),
 coalesce(d.expires,0),coalesce(x.expires,0),coalesce(x.request_id,''),coalesce(x.session_digest,'')
 FROM support_threads t LEFT JOIN accounts a ON t.account_id=a.id LEFT JOIN staff f ON f.id=t.assigned
 LEFT JOIN support_permissions d ON t.id=d.thread_id AND d.scope='diagnose' AND d.staff_id=t.assigned AND d.expires>$2
 LEFT JOIN support_permissions x ON t.id=x.thread_id AND x.scope='refresh' AND x.staff_id=t.assigned AND x.expires>$2 `

func readThread(r pgx.Row, q *request) (api.Thread, error) {
	var v api.Thread
	var mail, owner, session string
	e := r.Scan(&v.ID, &v.Member, &mail, &owner, &v.Owner, &v.Closed, &v.Latest, &v.Seen, &v.PeerSeen, &v.Unread, &v.DiagnoseUntil, &v.RefreshUntil, &v.RefreshID, &session)
	if e != nil {
		return v, e
	}
	v.Assigned = owner != ""
	v.OwnerID = owner
	v.Label = "访客 · " + v.ID[:min(6, len(v.ID))]
	if v.Member {
		v.Label = "会员 · " + v.ID[:min(6, len(v.ID))]
		if q.staff.ID != "" && owner == q.staff.ID {
			first, domain, _ := strings.Cut(mail, "@")
			if len(first) > 0 {
				v.Label = string([]rune(first)[0]) + "***@" + domain
			}
		}
	}
	if q.staff.ID != "" {
		v.Mine = owner == q.staff.ID
		v.Seen, v.PeerSeen = v.PeerSeen, v.Seen
	} else if q.token != session {
		v.RefreshID = ""
	}
	if !v.Mine && q.staff.ID != "" {
		v.RefreshID = ""
		v.RefreshUntil = 0
		v.DiagnoseUntil = 0
	}
	return v, nil
}
func threadFor(q *request, tx pgx.Tx, thread string) (api.Thread, error) {
	if thread == "" || !shortName.MatchString(thread) {
		return api.Thread{}, bad
	}
	now := time.Now().Unix()
	return readThread(tx.QueryRow(q, threadSQL+` WHERE t.id=$3 AND (
 ($1 AND t.assigned=$4 AND NOT t.closed AND f.enabled) OR
 (NOT $1 AND (t.account_id=$5 OR (t.id=$6 AND t.guest_digest=$7 AND t.guest_until>$2)))) FOR UPDATE OF t`, q.staff.ID != "", now, thread, q.staff.ID, q.account, q.visitor, q.token), q)
}
func (s *Server) openThread(q *request) (any, error) {
	var t api.Thread
	e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		thread := q.visitor
		if q.account != "" {
			if e := lockAccount(q, tx, q.account); e != nil {
				return e
			}
			if _, e := tx.Exec(q, "INSERT INTO support_threads(id,account_id) VALUES($1,$2) ON CONFLICT(account_id) DO NOTHING", id(), q.account); e != nil {
				return e
			}
			if e := tx.QueryRow(q, "SELECT id FROM support_threads WHERE account_id=$1", q.account).Scan(&thread); e != nil {
				return e
			}
		}
		var e error
		t, e = threadFor(q, tx, thread)
		return e
	})
	return t, e
}
func (s *Server) threadStatus(q *request) (any, error) {
	t, e := readThread(s.DB.QueryRow(q, threadSQL+" WHERE t.account_id=$3 OR (t.id=$4 AND t.guest_digest=$5 AND t.guest_until>$2)", false, time.Now().Unix(), q.account, q.visitor, q.token), q)
	if errors.Is(e, pgx.ErrNoRows) {
		return api.Thread{}, nil
	}
	return t, e
}
func (s *Server) queue(q *request) (any, error) {
	if _, err := s.DB.Exec(q, "UPDATE staff SET desk_seen=$2 WHERE id=$1 AND enabled AND desk_seen<$2::bigint-20", q.staff.ID, time.Now().Unix()); err != nil {
		return nil, err
	}
	rows, e := s.DB.Query(q, threadSQL+` WHERE t.latest>0 AND NOT t.closed AND (t.assigned IS NULL OR t.assigned=$3)
 AND (t.account_id IS NOT NULL OR t.guest_until>$2) ORDER BY t.assigned IS NULL DESC, CASE WHEN t.assigned IS NULL THEN t.latest END ASC,t.latest DESC,t.id LIMIT 150`, true, time.Now().Unix(), q.staff.ID)
	if e != nil {
		return nil, e
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (api.Thread, error) { return readThread(r, q) })
}

const messageFields = `seq,from_staff,sender,body,created,coalesce(file_id,'')`

func (s *Server) messages(q *request) (any, error) {
	var seek api.ChatCursor
	if q.decode(&seek) != nil || seek.After < 0 || seek.Before < 0 || seek.Before > 0 && seek.After > 0 {
		return nil, bad
	}
	var v api.ChatPage
	e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		var e error
		v.Thread, e = threadFor(q, tx, seek.Thread)
		if e != nil {
			return e
		}
		sort := " DESC"
		if seek.After > 0 {
			sort = " ASC"
		}
		rows, e := tx.Query(q, "SELECT "+messageFields+" FROM support_messages WHERE thread_id=$1 AND seq>$2 AND ($3::bigint=0 OR seq<$3) ORDER BY seq"+sort+" LIMIT 61", seek.Thread, seek.After, seek.Before)
		if e != nil {
			return e
		}
		v.Messages, e = pgx.CollectRows(rows, pgx.RowToStructByPos[api.ChatMessage])
		if e != nil {
			return e
		}
		if len(v.Messages) > 60 {
			v.Messages = v.Messages[:60]
			v.More = true
		}
		if seek.After == 0 {
			slices.Reverse(v.Messages)
		}
		return nil
	})
	return v, e
}

func (s *Server) readMessages(q *request) (any, error) {
	var in api.ChatRead
	if q.decode(&in) != nil || in.Seq <= 0 {
		return nil, bad
	}
	e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if _, e := threadFor(q, tx, in.Thread); e != nil {
			return e
		}
		field := "member_seen"
		if q.staff.ID != "" {
			field = "staff_seen"
		}
		tag, e := tx.Exec(q, "UPDATE support_threads SET "+field+"=GREATEST("+field+",$1) WHERE id=$2 AND EXISTS(SELECT 1 FROM support_messages WHERE seq=$1 AND thread_id=$2)", in.Seq, in.Thread)
		if e == nil && tag.RowsAffected() != 1 {
			return bad
		}
		if e != nil {
			return e
		}
		if q.visitor != "" {
			return nil
		}
		_, e = tx.Exec(q, `UPDATE notification_messages m SET read_at=$3,received=CASE WHEN received=0 THEN $3 ELSE received END FROM notification_events n
 WHERE n.id=m.event_id AND m.resource=$1 AND m.read_at=0 AND m.visible AND (n.fields->>'seq')::bigint<=$2 AND
 ((m.audience='user' AND n.kind='support.reply' AND m.recipient=$4) OR (m.audience='support' AND m.recipient=(SELECT account_id FROM staff WHERE id=$5)))`, in.Thread, in.Seq, time.Now().Unix(), q.account, q.staff.ID)
		return e
	})
	return api.Result{OK: true}, e
}
func (s *Server) photo(q *request) (any, error) {
	var result api.ChatPhoto
	e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		var thread string
		file := q.r.PathValue("id")
		if e := tx.QueryRow(q, "SELECT thread_id FROM support_messages WHERE file_id=$1", file).Scan(&thread); e != nil {
			return e
		}
		if _, e := threadFor(q, tx, thread); e != nil {
			return e
		}
		return tx.QueryRow(q, "SELECT mime,bytes FROM support_images WHERE id=$1", file).Scan(&result.Type, &result.Image)
	})
	return result, e
}
func (s *Server) sendMessage(q *request) (any, error) {
	var in api.ChatPost
	if q.decode(&in) != nil || !shortName.MatchString(in.Key) || len(in.Text) > 6000 || strings.ContainsRune(in.Text, 0) || (strings.TrimSpace(in.Text) == "" && len(in.Image) == 0) {
		return nil, bad
	}
	staff := q.staff.ID != ""
	sender, name, recipient := q.account, "用户", "support"
	if staff {
		sender = q.staff.ID
		name = q.staff.Name
		recipient = "customer"
	} else if q.visitor != "" {
		sender = "guest-" + q.visitor
		name = "访客"
	}
	var v api.ChatMessage
	if !s.throttle(q.r, "chat-"+sender, 45) {
		return nil, api.Error{Code: "retry_later"}
	}
	e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		t, e := threadFor(q, tx, in.Thread)
		if e != nil {
			return e
		}
		fingerprint := digest(in)
		var old string
		e = tx.QueryRow(q, "SELECT "+messageFields+",fingerprint FROM support_messages WHERE thread_id=$1 AND actor=$2 AND op_key=$3", t.ID, sender, in.Key).Scan(&v.Seq, &v.Staff, &v.Name, &v.Text, &v.At, &v.File, &old)
		if e == nil {
			if old != fingerprint {
				return conflict
			}
			return nil
		}
		if !errors.Is(e, pgx.ErrNoRows) {
			return e
		}
		now := time.Now().Unix()
		var file any
		var pic api.ChatPhoto
		if len(in.Image) > 0 {
			var recent int
			if e = tx.QueryRow(q, "SELECT count(*) FROM support_messages WHERE thread_id=$1 AND created>$2 AND file_id IS NOT NULL", t.ID, now-3600).Scan(&recent); e != nil {
				return e
			}
			if recent >= 30 {
				return api.Error{Code: "retry_later"}
			}
			if pic, e = media.Photo(in.Image); e != nil {
				return e
			}
			file = id()
		}
		e = tx.QueryRow(q, `INSERT INTO support_messages(thread_id,actor,from_staff,sender,body,op_key,fingerprint,created,file_id)
  VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9) RETURNING `+messageFields, t.ID, sender, staff, name, strings.TrimSpace(in.Text), in.Key, fingerprint, now, file).Scan(&v.Seq, &v.Staff, &v.Name, &v.Text, &v.At, &v.File)
		if e != nil {
			return e
		}
		if file != nil {
			if _, e = tx.Exec(q, "INSERT INTO support_images(id,mime,bytes) VALUES($1,$2,$3)", file, pic.Type, pic.Image); e != nil {
				return e
			}
		}
		if _, e = tx.Exec(q, "UPDATE support_threads SET latest=$1,closed=false WHERE id=$2", now, t.ID); e != nil {
			return e
		}
		_, e = tx.Exec(q, "INSERT INTO notices(id,topic,ref,audience,created) VALUES($1,'message',$2,$3,$4)", id(), strconv.FormatInt(v.Seq, 10), recipient, now)
		if e != nil {
			return e
		}
		return enqueueConversation(q, tx, t.ID, v.Seq, staff, in.Text, now)
	})
	return v, e
}
