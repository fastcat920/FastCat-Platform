package control

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

//go:embed announcement_feed.sql
var announcementFeedSchema string

func init() {
	for k, text := range map[string][2]string{
		"normal": {"普通公告", "Announcement"}, "important": {"重要公告", "Important announcement"},
		"maintenance": {"节点维护", "Node maintenance"},
		"urgent":      {"紧急公告", "Urgent announcement"}, "marketing": {"营销公告", "Offer announcement"},
	} {
		noticeCatalog["announcement."+k] = noticeSpec{text[0], "user", "announcement", noticeText{"{headline}", "请打开公告查看详情。"}, noticeText{"{headline}", "Open the announcement for details."}, []string{"headline"}}
	}
}
func (s *Server) announcementFeedRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /v1/admin/announcements/{article}/stats", s.wrap(s.announcementStats, "admin"))
	m.HandleFunc("POST /v1/public/announcements/view", s.wrap(s.announcementPublicView, "public"))
	m.HandleFunc("GET /v1/public/announcements", s.wrap(s.announcementFeed, "public"))
	m.HandleFunc("GET /v1/public/announcements/{article}", s.wrap(s.announcementFeed, "public"))
	m.HandleFunc("GET /v1/account/announcements", s.wrap(s.announcementFeed, "user"))
	m.HandleFunc("GET /v1/account/announcements/{article}", s.wrap(s.announcementFeed, "user"))
	m.HandleFunc("POST /v1/account/announcements/view", s.wrap(s.announcementView, "user"))
	m.HandleFunc("POST /v1/account/announcements/receipt", s.wrap(s.announcementReceipt, "user"))
}
func (s *Server) announcementFeed(q *request) (any, error) {
	id := q.r.PathValue("article")
	if id != "" && !shortName.MatchString(id) {
		return nil, bad
	}
	var result json.RawMessage
	err := s.DB.QueryRow(q, `SELECT coalesce(jsonb_agg(jsonb_build_object(
 'id',a.id,'number',a.number,'title',a.title,'title_en',a.title_en,'body_en',CASE WHEN $4<>'' THEN a.body_en ELSE '' END,'body',CASE WHEN $4<>'' THEN a.body ELSE '' END,
 'round',a.round,'locale',a.locale,'revision',a.revision,'level',a.policy->>'level','pinned',a.pinned,
 'starts',CASE WHEN a.starts=0 THEN a.updated ELSE a.starts END,'ends',a.ends,'read',coalesce(r.read_at,0),'opened',coalesce(r.opened,0),'dismissed',coalesce(r.dismissed,false))
 ORDER BY (a.policy->>'level'='urgent') DESC,a.pinned DESC,CASE WHEN a.starts=0 THEN a.updated ELSE a.starts END DESC,a.number DESC),'[]'::jsonb)
 FROM localized_announcements a LEFT JOIN announcement_receipts r ON r.account_id=$2 AND r.article=a.id AND r.round=a.round
 WHERE `+announcementOpen+` AND ($4='' OR a.id=$4) AND CASE WHEN $2='' THEN (a.policy->>'site')::boolean
 ELSE ann_can_read(a.policy,$2,$3,$1) END`, time.Now().Unix(), q.account, q.device, id).Scan(&result)
	return result, err
}
func (s *Server) announcementReceipt(q *request) (any, error) {
	var r struct {
		ID              string
		Round, Revision int64
		Read, Dismiss   bool
	}
	if q.decode(&r) != nil || r.Read && r.Dismiss || !shortName.MatchString(r.ID) || r.Round < 0 || r.Revision <= 0 {
		return nil, bad
	}
	now := time.Now().Unix()
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		var allowed bool
		if err := tx.QueryRow(q, `SELECT EXISTS(SELECT 1 FROM announcement_list a WHERE `+announcementOpen+` AND a.id=$2 AND a.round=$3 AND a.revision=$4 AND ann_can_read(a.policy,$5,$6,$1))`, now, r.ID, r.Round, r.Revision, q.account, q.device).Scan(&allowed); err != nil {
			return err
		}
		if !allowed {
			return conflict
		}
		if err := lockAnn(q, tx, r.ID, q.account); err != nil {
			return err
		}
		// Dismissing hides this round across devices without acknowledging the body.
		if r.Dismiss {
			_, err := tx.Exec(q, `INSERT INTO announcement_receipts(article,round,account_id,received,dismissed)
 VALUES($1,$2,$3,$4,true)
 ON CONFLICT(article,round,account_id) DO UPDATE SET dismissed=true WHERE NOT announcement_receipts.dismissed`, r.ID, r.Round, q.account, now)
			return err
		}
		var read int64
		if r.Read {
			read = now
		}
		// Lock in message -> receipt order, the same as the normal inbox.
		if _, err := tx.Exec(q, `UPDATE notification_messages SET received=CASE WHEN received=0 THEN $4 ELSE received END,
 read_at=CASE WHEN read_at=0 THEN $5 ELSE read_at END
 WHERE resource=$1 AND ann_round=$2 AND recipient=$3 AND (received=0 OR (read_at=0 AND $5>0))`, r.ID, r.Round, q.account, now, read); err != nil {
			return err
		}
		surface := "member"
		if q.device != "" {
			surface = "app"
		}
		_, err := tx.Exec(q, `INSERT INTO announcement_receipts AS a(article,round,account_id,received,read_at,opened,first_surface)
 VALUES($1,$2,$3,$4,$5,$5,CASE WHEN $5::bigint>0 THEN $6 ELSE '' END)
 ON CONFLICT(article,round,account_id) DO UPDATE SET
 read_at=CASE WHEN a.read_at=0 THEN excluded.read_at ELSE a.read_at END,
 opened=excluded.opened,first_surface=excluded.first_surface
 WHERE a.opened=0 AND excluded.opened>0`, r.ID, r.Round, q.account, now, read, surface)
		return err
	})
	return true, err
}
func lockAnn(ctx context.Context, tx pgx.Tx, id, uid string) error {
	_, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", "article/"+id+"/"+uid)
	return err
}
func scheduleAnn(ctx context.Context, tx pgx.Tx, a, prev announcement, now int64) error {
	if !a.Published || a.Round != prev.Round {
		if _, err := tx.Exec(ctx, "UPDATE announcement_runs SET cancelled=true WHERE article=$1 AND NOT cancelled", a.ID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE notification_deliveries d SET state='skipped',code='WITHDRAWN',updated=$2 FROM notification_messages m
 WHERE m.id=d.message_id AND m.resource=$1 AND m.ann_round IS NOT NULL AND d.state='queued'`, a.ID, now); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE notification_messages SET visible=false WHERE ann_round IS NOT NULL AND resource=$1 AND visible", a.ID); err != nil {
			return err
		}
	}
	if a.Published && a.Round == prev.Round && (a.Title != prev.Title || a.TitleEN != prev.TitleEN) {
		if _, err := tx.Exec(ctx, `UPDATE notification_messages SET title=CASE WHEN language='en' THEN $5 ELSE $3 END
 WHERE resource=$1 AND ann_round=$2 AND title=CASE WHEN language='en' THEN $6 ELSE $4 END`, a.ID, a.Round, a.Title, prev.Title, a.headline("en"), prev.headline("en")); err != nil {
			return err
		}
	}
	if !a.Published || a.Round == 0 {
		return nil
	}
	_, err := tx.Exec(ctx, `INSERT INTO announcement_runs(article,round,starts) VALUES($1,$2,$3)
 ON CONFLICT(article,round) DO UPDATE SET starts=excluded.starts WHERE announcement_runs.issued=0`, a.ID, a.Round, a.Starts)
	return err
}
func (s *Server) issueAnnouncement(ctx context.Context, now int64) (bool, error) {
	found := false
	err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		var item string
		var round int64
		err := tx.QueryRow(ctx, `SELECT article,round FROM announcement_runs WHERE NOT cancelled AND issued=0 AND starts<=$1 ORDER BY starts,article FOR UPDATE SKIP LOCKED LIMIT 1`, now).Scan(&item, &round)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		found = true
		// One database snapshot, one event per eligible account. No provider calls
		// or enumeration of users on the admin HTTP request.
		_, err = tx.Exec(ctx, `INSERT INTO notification_events(kind,ref,target,fields,created,due)
 SELECT 'announcement.'||(a.policy->>'level'),a.id||'/'||a.round::text,u.id,
 jsonb_build_object('resource',a.id,'round',a.round::text,'headline',a.title),a.starts,$1
 FROM announcement_list a JOIN accounts u ON NOT u.suspended AND u.closed_at=0
 WHERE a.id=$2 AND a.round=$3 AND a.published AND a.starts<=$1 AND (a.ends=0 OR a.ends>$1)
 AND ann_recipient(a.policy,u.id,$1)
 ON CONFLICT DO NOTHING`, now, item, round)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "UPDATE announcement_runs SET issued=$3 WHERE article=$1 AND round=$2", item, round, now)
		return err
	})
	return found, err
}
func currentAnn(ctx context.Context, db channelReader, data map[string]string, uid string, now int64) (a announcement, ok bool, err error) {
	a, err = loadAnnouncement(ctx, db, data["resource"])
	if errors.Is(err, pgx.ErrNoRows) {
		return a, false, nil
	}
	if err != nil || !a.live(now) {
		return a, false, err
	}
	err = db.QueryRow(ctx, "SELECT $1::bigint::text=$2 AND ann_recipient($3::jsonb,$4,$5)", a.Round, data["round"], a.Policy, uid, now).Scan(&ok)
	if ok {
		data["headline"] = a.Title
	}
	return
}
func isAnn(k string, fields map[string]string) bool {
	return strings.HasPrefix(k, "announcement.") && fields["preview"] != "yes"
}
func prepareAnn(ctx context.Context, tx pgx.Tx, e noticeEvent, uid string, now int64) (announcement, int64, bool, error) {
	a, ok, err := currentAnn(ctx, tx, e.Fields, uid, now)
	if err != nil || !ok {
		return a, 0, false, err
	}
	if err = lockAnn(ctx, tx, a.ID, uid); err != nil {
		return a, 0, false, err
	}
	var read int64
	err = tx.QueryRow(ctx, "SELECT coalesce((SELECT read_at FROM announcement_receipts WHERE article=$1 AND round=$2 AND account_id=$3),0)", a.ID, a.Round, uid).Scan(&read)
	return a, read, true, err
}

func (a announcement) headline(language string) string {
	if language == "en" && a.TitleEN != "" {
		return a.TitleEN
	}
	return a.Title
}
