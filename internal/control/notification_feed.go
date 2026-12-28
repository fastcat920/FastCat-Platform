package control

import (
	"encoding/json"
	"net/http"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
)

func (s *Server) feedRoutes(m *http.ServeMux) {
	s.nativeInboxRoutes(m)
	m.HandleFunc("GET /v1/account/notifications", s.wrap(s.noticeFeed, "user"))
	m.HandleFunc("POST /v1/account/notifications/list", s.wrap(s.noticeFeed, "user"))
	m.HandleFunc("POST /v1/account/notifications/receipt", s.wrap(s.noticeReceipt, "user"))
	m.HandleFunc("GET /v1/account/notifications/preferences", s.wrap(s.notificationPreferences, "user"))
	m.HandleFunc("POST /v1/account/notifications/preferences", s.wrap(s.notificationPreferences, "user"))
}

type noticeProfile struct {
	Topics      []memberTopic     `json:"topics,omitempty"`
	Revision    int64             `json:"revision"`
	Preferences noticePreferences `json:"preferences"`
}

func (s *Server) notificationPreferences(q *request) (any, error) {
	uid, _, err := s.noticeIdentity(q)
	if err != nil {
		return nil, err
	}
	if q.account == "" {
		uid = preferenceOwner(uid, "support")
	}
	if q.r.Method == "GET" {
		p, rev, err := noticePrefs(q, s.DB, uid)
		if err != nil {
			return nil, err
		}
		return map[string]any{"preferences": p, "revision": rev, "topics": memberTopics}, nil
	}
	var data noticeProfile
	if q.decode(&data) != nil {
		return nil, bad
	}
	p := data.Preferences
	if data.Revision < 0 || p.Language != "en" && p.Language != "zh" || p.QuietStart < 0 || p.QuietStart > 1439 || p.QuietEnd < 0 || p.QuietEnd > 1439 || p.Offset < -720 || p.Offset > 840 || !uniqueValues(p.Muted) || !uniqueValues(p.Disabled) {
		return nil, bad
	}
	for _, kind := range p.Muted {
		if _, ok := noticeCatalog[kind]; !ok {
			return nil, bad
		}
	}
	for _, ch := range p.Disabled {
		if !slices.Contains(noticeChannels, ch) || ch == "inbox" {
			return nil, bad
		}
	}
	if p.Disabled == nil {
		p.Disabled = []string{}
	}
	if p.Muted == nil {
		p.Muted = []string{}
	}
	return true, pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(q, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", "noticeprefs/"+uid); err != nil {
			return err
		}
		prev, rev, err := noticePrefs(q, tx, uid)
		if p.Marketing == nil {
			p.Marketing = prev.Marketing
		}
		if err != nil {
			return err
		}
		if rev != data.Revision {
			return conflict
		}
		_, err = tx.Exec(q, `INSERT INTO notification_preferences(account_id,config,revision) VALUES($1,$2,$3)
 ON CONFLICT(account_id) DO UPDATE SET config=excluded.config,revision=excluded.revision`, uid, p, rev+1)
		return err
	})
}
func (s *Server) noticeIdentity(q *request) (string, []string, error) {
	if q.account != "" {
		return q.account, []string{"user"}, nil
	}
	var uid string
	var admin, staff bool
	if err := s.DB.QueryRow(q, `SELECT s.account_id,s.role='manager',(s.role='manager' OR (s.employee AND s.role='support')) AND NOT EXISTS(SELECT FROM notification_duty d WHERE d.staff_id=s.id AND NOT d.seat_enabled)
 FROM staff s JOIN accounts a ON a.id=s.account_id WHERE s.id=$1 AND s.enabled AND NOT a.suspended AND a.closed_at=0`, q.staff.ID).Scan(&uid, &admin, &staff); err != nil {
		return "", nil, forbidden
	}
	scopes := []string{}
	if admin {
		scopes = append(scopes, "admin")
	}
	if staff {
		scopes = append(scopes, "support")
	}
	return uid, scopes, nil
}

// Aggregate over the complete visible inbox, independent of page size. Home
// owns the inbox total. Profile adds live chat unread on the client, so a
// support.reply notification must not also be counted as a profile item.
const noticeTabs = `jsonb_build_object(
 'store',count(*) FILTER (WHERE m.destination IN ('store','coupons')),
 'invite',count(*) FILTER (WHERE m.destination='invite'),
 'profile',count(*) FILTER (WHERE m.destination IN ('orders','devices','gifts','wallet','releases')))`

const noticeScope = `m.visible AND m.recipient=$1 AND m.audience=ANY($2::text[])`

func (s *Server) noticeFeed(q *request) (any, error) {
	var in struct {
		Before       int64
		Message      int64
		MessagesOnly bool
	}
	if q.r.Method == "POST" && (q.decode(&in) != nil || in.Before < 0 || in.Message < 0 || in.Before > 0 && in.Message > 0) {
		return nil, bad
	}
	uid, scopes, err := s.noticeIdentity(q)
	if err != nil {
		return nil, err
	}
	var raw json.RawMessage
	err = s.DB.QueryRow(q, `SELECT (SELECT jsonb_build_object('rewards',true,'unread',count(*),'unreadByTab',`+noticeTabs+`) FROM notification_messages m WHERE `+noticeScope+` AND m.read_at=0 AND ann_inbox(m.recipient,$5,m.resource,m.ann_round,$6)) || jsonb_build_object(
 'items',COALESCE((SELECT jsonb_agg(t ORDER BY t.id DESC) FROM (
 SELECT m.id,e.kind,m.title,m.body,m.destination,m.resource,m.created,m.read_at AS read,m.received
 FROM notification_messages m JOIN notification_events e ON m.event_id=e.id WHERE `+noticeScope+` AND ann_inbox(m.recipient,$5,m.resource,m.ann_round,$6) AND (NOT $7::boolean OR m.destination <> 'announcement') AND ($3::bigint=0 OR m.id<$3) AND ($4::bigint=0 OR m.id=$4) ORDER BY m.id DESC LIMIT 50) t),'[]'::jsonb))`, uid, scopes, in.Before, in.Message, q.device, time.Now().Unix(), in.MessagesOnly && in.Message == 0 && q.account != "").Scan(&raw)
	return raw, err
}
func (s *Server) noticeReceipt(q *request) (any, error) {
	var in struct {
		IDs  []int64
		Read bool
	}
	if q.decode(&in) != nil || len(in.IDs) == 0 || len(in.IDs) > 50 || !uniqueValues(in.IDs) {
		return nil, bad
	}
	uid, scopes, err := s.noticeIdentity(q)
	if err != nil {
		return nil, err
	}
	now := time.Now().Unix()
	err = pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if in.Read {
			// Acquire the legacy record first on both paths so two clients reading
			// the same reward do not deadlock or resurrect unread counts.
			if _, err := tx.Exec(q, `UPDATE marketing_events r SET read_at=$4 FROM notification_messages m
 WHERE `+noticeScope+` AND m.id=ANY($3::bigint[]) AND r.id=m.reward_id AND r.account_id=m.recipient AND r.read_at=0`, uid, scopes, in.IDs, now); err != nil {
				return err
			}
		}
		_, err := tx.Exec(q, `UPDATE notification_messages m SET received=CASE WHEN received=0 THEN $4 ELSE received END,
 read_at=CASE WHEN $5 AND read_at=0 THEN $4 ELSE read_at END
 WHERE `+noticeScope+` AND m.id=ANY($3::bigint[]) AND ann_inbox(m.recipient,$6,m.resource,m.ann_round,$4) AND (received=0 OR ($5 AND read_at=0))`, uid, scopes, in.IDs, now, in.Read, q.device)
		return err
	})
	return true, err
}
