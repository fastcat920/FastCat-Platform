package control

import (
	_ "embed"
	"errors"
	"fastcat.local/platform/internal/media"
	"unicode/utf8"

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
	m.HandleFunc("GET /v1/admin/assistance", s.wrap(s.assistCenter, "admin"))
	m.HandleFunc("POST /v1/admin/assistance", s.wrap(s.assistCenter, "admin"))
	m.HandleFunc("POST /v1/admin/support/{id}/assist", s.wrap(s.remoteAssist, "admin"))
	m.HandleFunc("POST /v1/support/assist/task", s.wrap(s.assistTask, "device"))
	m.HandleFunc("POST /v1/support/assist", s.wrap(s.remoteAssist, "user"))
	m.HandleFunc("POST /v1/support/guest", s.wrap(s.guest, "login"))
	m.HandleFunc("POST /v1/support/link", s.wrap(s.linkThread, "user"))
	m.HandleFunc("POST /v1/support/open", s.wrap(s.openThread, "chat"))
	m.HandleFunc("GET /v1/support/status", s.wrap(s.threadStatus, "chat"))
	m.HandleFunc("POST /v1/support/self-check", s.wrap(s.selfCheck, "user"))
	m.HandleFunc("POST /v1/support/consent", s.wrap(s.consent, "user"))
	m.HandleFunc("POST /v1/support/refreshed", s.wrap(s.refreshed, "device"))
	for prefix, scope := range map[string]string{"/v1/support/": "chat", "/v1/admin/support/": "admin"} {
		m.HandleFunc("GET "+prefix+"events", s.wrap(s.deskStream, scope))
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
	_, e := s.DB.Exec(q, "INSERT INTO support_threads(id,guest_digest,guest_key,guest_until,channel) VALUES($1,$2,$3,$4,'guest')", id(), api.Hash([]byte(r.Token)), v.Public, r.Expires)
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
		if errors.Is(e, pgx.ErrNoRows) {
			member = guest
		} else if e != nil {
			return e
		}
		if e = linkDeskThreads(q, tx, member, guest); e != nil {
			return e
		}
		result, e = threadFor(q, tx, member)
		return e
	})
	return result, e
}

const threadSQL = `SELECT coalesce((SELECT max(e.seq) FROM assist_grants g JOIN assist_events e ON e.request_id=g.id WHERE g.thread_id=t.id AND g.round_no=t.round_no),0),t.id,t.account_id IS NOT NULL,coalesce(a.email,''),coalesce(t.assigned,''),coalesce(f.name,''),t.closed,t.latest,
 t.member_seen,t.staff_seen,
 (SELECT count(*) FROM support_messages m WHERE m.thread_id=t.id AND m.from_staff<>$1 AND (NOT $1 OR m.round_no=t.round_no) AND m.seq>CASE WHEN $1 THEN t.staff_seen ELSE t.member_seen END),
 coalesce(d.expires,0),coalesce(x.expires,0),coalesce(x.request_id,''),coalesce(x.session_digest,''),t.round_no,t.channel,
 CASE WHEN t.closed THEN 'closed' WHEN t.assigned IS NOT NULL THEN 'human' WHEN t.ai_active THEN 'ai' WHEN t.latest>0 THEN 'waiting' ELSE 'new' END,
 coalesce((SELECT waiting_since FROM notification_waiting WHERE thread_id=t.id),0),
 coalesce(r.rating,0),coalesce(` + deskRateable + `,false),t.desk_subject,t.desk_priority,t.desk_due,t.desk_progress,t.desk_revision,coalesce(r.desk_note,''),CASE WHEN $1 THEN a.avatar
 WHEN NOT t.closed AND f.enabled THEN (SELECT avatar FROM accounts WHERE id=f.account_id AND closed_at=0) END
 FROM support_threads t LEFT JOIN accounts a ON t.account_id=a.id LEFT JOIN staff f ON f.id=t.assigned
 LEFT JOIN support_rounds r ON r.thread_id=t.id AND r.round_no=t.round_no
 LEFT JOIN support_permissions d ON t.id=d.thread_id AND d.scope='diagnose' AND d.staff_id=t.assigned AND d.expires>$2
 LEFT JOIN support_permissions x ON t.id=x.thread_id AND x.scope='refresh' AND x.staff_id=t.assigned AND x.expires>$2 `

func readThread(r pgx.Row, q *request) (api.Thread, error) {
	var v api.Thread
	var mail, owner, session string
	var avatar []byte
	e := r.Scan(&v.AssistRevision, &v.ID, &v.Member, &mail, &owner, &v.Owner, &v.Closed, &v.Latest, &v.Seen, &v.PeerSeen, &v.Unread, &v.DiagnoseUntil, &v.RefreshUntil, &v.RefreshID, &session, &v.Round, &v.Channel, &v.State, &v.WaitingSince, &v.Rating, &v.CanRate, &v.Subject, &v.Priority, &v.Due, &v.Progress, &v.DeskRevision, &v.Note, &avatar)
	if e != nil {
		return v, e
	}
	if q.staff.ID == "" {
		v.Subject = ""
		v.Priority = 0
		v.Due = 0
		v.Progress = ""
		v.DeskRevision = 0
	}
	if q.staff.ID == "" || q.staff.ID != owner || v.Closed {
		v.Note = ""
	}
	v.Assigned = owner != ""
	v.OwnerID = owner
	if q.staff.ID == "" && v.Assigned && !v.Closed {
		v.OwnerAvatar = avatar
	}
	v.Label = "访客 · " + v.ID[:min(6, len(v.ID))]
	if v.Member {
		v.Label = "会员 · " + v.ID[:min(6, len(v.ID))]
		if q.staff.ID == "" && q.account != "" && mail != "" {
			v.Label, _, _ = strings.Cut(mail, "@")
		}
		if q.staff.ID != "" && (owner == q.staff.ID || q.staff.HasRole("manager")) && q.seatCan("profile") && mail != "" {
			v.Label = mail
			v.Avatar = avatar
		}
	}
	if q.staff.ID != "" {
		v.Mine = owner == q.staff.ID
		v.Seen, v.PeerSeen = v.PeerSeen, v.Seen
	} else if q.token != session {
		v.RefreshID = ""
	}
	if q.staff.ID != "" && (!v.Mine || !q.seatCan("diagnose")) {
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
			if _, e := tx.Exec(q, "INSERT INTO support_threads(id,account_id,channel) VALUES($1,$2,$3) ON CONFLICT(account_id) DO NOTHING", id(), q.account, chatChannel(q)); e != nil {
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
	if q.account != "" && q.device != "" && q.r.Header.Get("X-FCP-Assist") == "1" {
		if err := registerAssistance(q, s.DB, time.Now().Unix()); err != nil {
			return nil, err
		}
	}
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
 AND (t.account_id IS NOT NULL OR t.guest_until>$2) ORDER BY t.assigned IS NULL DESC, CASE WHEN t.assigned IS NULL THEN COALESCE((SELECT waiting_since FROM notification_waiting WHERE thread_id=t.id),t.latest) END ASC,t.latest DESC,t.id LIMIT 150`, true, time.Now().Unix(), q.staff.ID)
	if e != nil {
		return nil, e
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (api.Thread, error) { return readThread(r, q) })
}

const messageFields = `CASE WHEN NOT from_staff THEN 'user' WHEN actor='desk/ai' THEN 'ai' WHEN actor='desk/system' THEN 'system' ELSE 'human' END,
 CASE WHEN from_staff AND actor NOT IN ('desk/ai','desk/system') THEN actor ELSE '' END,round_no,seq,from_staff,sender,body,created,coalesce(file_id,'')`

// Resolve only authorized messages in this page. Fetch each staff photo once,
// even on a page containing many replies from one agent.
func chatPresentation(q *request, tx pgx.Tx, page *api.ChatPage) error {
	if len(page.Messages) == 0 {
		return nil
	}
	// Use the same permission-filtered identity for historical messages
	// and their previews. Never store the account email in the transcript.
	display, _, _ := strings.Cut(page.Thread.Label, "@")
	ids := make([]int64, 0, len(page.Messages))
	for i, m := range page.Messages {
		ids = append(ids, m.Seq)
		if !m.Staff {
			page.Messages[i].Name = display
		}
	}
	staff := q.staff.ID != ""
	actor := q.account
	if staff {
		actor = q.staff.ID
	} else if q.visitor != "" {
		actor = "guest-" + q.visitor
	}
	rows, err := tx.Query(q, `WITH visible AS (
 SELECT seq,actor,from_staff,op_key,reply_to,round_no,min(seq) OVER(PARTITION BY actor,from_staff) AS ref
 FROM support_messages WHERE thread_id=$1 AND seq=ANY($2::bigint[])
 )
 SELECT v.seq, CASE WHEN v.from_staff AND v.actor NOT IN ('desk/ai','desk/system') THEN v.ref ELSE 0 END,
 CASE WHEN v.from_staff=$3 AND v.actor=$4 THEN v.op_key ELSE '' END,a.avatar,
 coalesce(o.seq,0),coalesce(o.sender,''),coalesce(left(o.body,160),''),
 coalesce(o.from_staff,false),coalesce(o.actor='desk/ai',false)
 FROM visible v
 LEFT JOIN support_messages o ON o.seq=v.reply_to AND o.thread_id=$1 AND o.round_no=v.round_no
 LEFT JOIN staff s ON v.from_staff AND v.seq=v.ref AND s.id=v.actor
 LEFT JOIN accounts a ON a.id=s.account_id AND a.closed_at=0`, page.Thread.ID, ids, staff, actor)
	if err != nil {
		return err
	}
	defer rows.Close()
	page.Portraits = map[string][]byte{}
	page.Speakers = map[string]string{}
	page.OwnKeys = map[string]string{}
	for rows.Next() {
		var seq, ref int64
		var op string
		var photo []byte
		var original api.ChatMessage
		var ai bool
		if err := rows.Scan(&seq, &ref, &op, &photo, &original.Seq, &original.Name, &original.Text, &original.Staff, &ai); err != nil {
			return err
		}
		k := strconv.FormatInt(seq, 10)
		if original.Seq > 0 {
			if page.Quotes == nil {
				page.Quotes = make(map[string]api.ChatMessage)
			}
			original.Source = "user"
			if ai {
				original.Source = "ai"
			} else if original.Staff {
				original.Source = "human"
			} else {
				original.Name = display
			}
			original.Text = strings.Join(strings.Fields(original.Text), " ")
			page.Quotes[k] = original
		}
		if op != "" {
			page.OwnKeys[k] = op
		}
		if ref > 0 {
			key := strconv.FormatInt(ref, 10)
			page.Speakers[k] = key
			if len(photo) > 0 {
				page.Portraits[key] = photo
			}
		}
	}
	return rows.Err()
}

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
		rows, e := tx.Query(q, "SELECT "+messageFields+" FROM support_messages WHERE thread_id=$1 AND seq>$2 AND ($3::bigint=0 OR seq<$3) AND ($4::boolean OR round_no=$5) ORDER BY seq"+sort+" LIMIT 61", seek.Thread, seek.After, seek.Before, q.staff.ID == "", v.Thread.Round)
		if e != nil {
			return e
		}
		v.Messages, e = pgx.CollectRows(rows, pgx.RowToStructByPos[api.ChatMessage])
		if e != nil {
			return e
		}
		if q.staff.ID == "" {
			for i := range v.Messages {
				m := &v.Messages[i]
				// Only a fresh request by the current seat can suggest a prompt.
				// A suggestion never grants permission.
				if seek.Before == 0 && v.Thread.Member && v.Thread.Assigned && !v.Thread.Closed &&
					m.Source == "human" && m.Actor == v.Thread.OwnerID && m.Round == v.Thread.Round &&
					m.Seq > v.Thread.Seen && m.Seq > v.AssistanceSeq && m.At >= time.Now().Unix()-300 {
					if scope := assistanceTemplate(m.Text); scope != "" {
						v.Assistance, v.AssistanceSeq = scope, m.Seq
					}
				}
				m.Actor = ""
			}
		}
		if v.Assistance != "" {
			policy, err := getAssistPolicy(q, tx)
			if err != nil {
				return err
			}
			if !policy.legacyPermitted(v.Assistance) {
				v.Assistance, v.AssistanceSeq = "", 0
			}
		}
		if len(v.Messages) > 60 {
			v.Messages = v.Messages[:60]
			v.More = true
		}
		if seek.After == 0 {
			slices.Reverse(v.Messages)
		}
		if seek.Before == 0 && v.Thread.Member && q.account != "" && q.device != "" && q.r.Header.Get("X-FCP-Assist") == "1" {
			now := time.Now().Unix()
			if e = registerAssistance(q, tx, now); e != nil {
				return e
			}
			if v.Thread.AssistRevision > 0 {
				if e = s.expireAssistance(q, tx, v.Thread, now); e != nil {
					return e
				}
				state, err := assistanceState(q, tx, v.Thread, now, true)
				if err != nil {
					return err
				}
				for _, g := range state.Grants {
					if g.Current && g.State == "pending" {
						if err = silenceAssistReminder(q, tx, v.Thread.ID); err != nil {
							return err
						}
						break
					}
				}
				v.Remote = &state
			} else {
				v.Remote = &api.AssistState{Now: now}
			}
		}
		return chatPresentation(q, tx, &v)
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
		chat, e := threadFor(q, tx, thread)
		if e != nil {
			return e
		}
		return tx.QueryRow(q, "SELECT i.mime,i.bytes FROM support_images i JOIN support_messages m ON m.file_id=i.id WHERE i.id=$1 AND ($2::boolean OR m.round_no=$3)", file, q.staff.ID == "", chat.Round).Scan(&result.Type, &result.Image)
	})
	return result, e
}
func (s *Server) sendMessage(q *request) (any, error) {
	var in struct {
		api.ChatPost
		TextFile      bool   `json:"text_file,omitempty"`
		Reply         string `json:"reply,omitempty"`
		ReplyRevision int64  `json:"reply_revision,omitempty"`
	}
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
		// A reopened conversation can be assigned to the same seat again.
		// Only legacy clients omit the draft's original round.
		if staff && in.Round != 0 && in.Round != t.Round {
			return conflict
		}
		fingerprint := digest(in)
		var old string
		e = tx.QueryRow(q, "SELECT "+messageFields+",fingerprint FROM support_messages WHERE thread_id=$1 AND actor=$2 AND op_key=$3", t.ID, sender, in.Key).Scan(&v.Source, &v.Actor, &v.Round, &v.Seq, &v.Staff, &v.Name, &v.Text, &v.At, &v.File, &old)
		if e == nil {
			if old != fingerprint {
				return conflict
			}
			return nil
		}
		if !errors.Is(e, pgx.ErrNoRows) {
			return e
		}
		// Handoff buttons bind to the visible round. Check after replay
		// lookup so a lost acknowledgement can still be recovered.
		if !staff && in.Round != 0 && (in.Round != t.Round || (in.Text == "转人工" && t.State != "ai" && t.State != "new")) {
			return conflict
		}
		if err := trackReply(q, tx, in.Reply, in.ReplyRevision, in.Text); err != nil {
			return err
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
			if in.TextFile {
				if !validChatLog(in.Image) {
					return bad
				}
				pic = api.ChatPhoto{Type: "text/plain", Image: in.Image}
			} else if pic, e = media.Photo(in.Image); e != nil {
				return e
			}
			file = id()
		}
		// Roll over only settled AI conversations. Never abandon the human queue.
		if !staff && t.State == "ai" && t.Latest > 0 && t.Latest <= now-60 && in.Text != "转人工" {
			tag, closeErr := tx.Exec(q, `UPDATE support_threads t SET closed=true WHERE id=$1 AND ai_active AND NOT human_only AND assigned IS NULL
 AND t.latest<=$2-60*coalesce((SELECT (a.dialogue->>'minutes')::int FROM desk_policy p JOIN support_ai_agents a ON a.id=p.config->>'agentId' WHERE p.singleton),30)
 AND NOT EXISTS(SELECT FROM desk_ai_jobs WHERE thread_id=t.id)
 AND (SELECT actor FROM support_messages WHERE thread_id=t.id ORDER BY seq DESC LIMIT 1)='desk/ai'`, t.ID, now)
			if closeErr != nil {
				return closeErr
			}
			if tag.RowsAffected() == 1 {
				t.Closed = true
			}
		}
		if !staff && (t.Closed || t.Latest == 0) {
			if e = startRound(q, tx, &t, now); e != nil {
				return e
			}
		}
		if in.ReplyTo != 0 {
			if in.ReplyTo < 0 || in.Round != t.Round {
				return conflict
			}
			var valid bool
			if e = tx.QueryRow(q, `SELECT EXISTS(SELECT FROM support_messages
				WHERE thread_id=$1 AND round_no=$2 AND seq=$3 AND actor<>'desk/system')`,
				t.ID, t.Round, in.ReplyTo).Scan(&valid); e != nil {
				return e
			}
			if !valid {
				return conflict
			}
		}
		var env any
		if !staff {
			env = messageEnvironment(q)
		}
		e = tx.QueryRow(q, `INSERT INTO support_messages(thread_id,actor,from_staff,sender,body,op_key,fingerprint,created,file_id,round_no,desk_environment,reply_to)
  VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,NULLIF($12::bigint,0)) RETURNING `+messageFields, t.ID, sender, staff, name, strings.TrimSpace(in.Text), in.Key, fingerprint, now, file, t.Round, env, in.ReplyTo).Scan(&v.Source, &v.Actor, &v.Round, &v.Seq, &v.Staff, &v.Name, &v.Text, &v.At, &v.File)
		if e != nil {
			return e
		}
		if file != nil {
			if _, e = tx.Exec(q, "INSERT INTO support_images(id,mime,bytes) VALUES($1,$2,$3)", file, pic.Type, pic.Image); e != nil {
				return e
			}
		}
		if _, e = tx.Exec(q, "UPDATE support_threads SET latest=$1,closed=false,desk_progress=CASE WHEN $3 THEN desk_progress ELSE 'active' END,desk_due=CASE WHEN $3 THEN desk_due ELSE 0 END,desk_revision=desk_revision+1 WHERE id=$2", now, t.ID, staff); e != nil {
			return e
		}
		_, e = tx.Exec(q, "INSERT INTO notices(id,topic,ref,audience,created) VALUES($1,'message',$2,$3,$4)", id(), strconv.FormatInt(v.Seq, 10), recipient, now)
		if e != nil {
			return e
		}
		if e = enqueueConversation(q, tx, t.ID, v.Seq, staff, in.Text, now); e != nil {
			return e
		}
		return recordReception(q, tx, t, now)
	})
	if e == nil && staff {
		wakeQueue(s.noticeWake)
		wakeQueue(s.pushWake)
	}
	return v, e
}

func validChatLog(b []byte) bool {
	if len(b) == 0 || len(b) > 524288 || !utf8.Valid(b) {
		return false
	}
	for _, v := range b {
		if v < 32 && v != 9 && v != 10 && v != 13 {
			return false
		}
	}
	return true
}
