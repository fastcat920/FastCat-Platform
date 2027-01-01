package control

import (
	"context"
	_ "embed"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

//go:embed announcements.sql
var announcementSchema string

type announcementOptions struct {
	announcementTarget
	Silent    bool     `json:"silent,omitempty"`
	Level     string   `json:"level"`
	Device    string   `json:"device,omitempty"`
	Channels  []string `json:"channels,omitempty"`
	Wait      int64    `json:"wait,omitempty"`
	Site      bool     `json:"site"`
	Member    bool     `json:"member"`
	App       bool     `json:"app"`
	Platforms []string `json:"platforms"`
}

type announcement struct {
	ID      string `json:"id"`
	Number  int64  `json:"number"`
	Title   string `json:"title"`
	Body    string `json:"body"`
	TitleEN string `json:"title_en,omitempty"`
	BodyEN  string `json:"body_en,omitempty"`

	Revision  int64               `json:"revision"`
	Locale    string              `json:"locale"`
	Published bool                `json:"published"`
	Pinned    bool                `json:"pinned"`
	Starts    int64               `json:"starts"`
	Ends      int64               `json:"ends"`
	Updated   int64               `json:"updated"`
	Round     int64               `json:"round"`
	Policy    announcementOptions `json:"policy"`
}
type announcementUpdate struct {
	Article announcement `json:"article"`
	Action  string       `json:"action"`
}

const announcementColumns = "id,number,title,body,title_en,body_en,revision,locale,published,pinned,starts,ends,updated,round,policy"
const announcementOpen = "published AND starts<=$1 AND (ends=0 OR ends>$1)"

func (s *Server) announcementRoutes(m *http.ServeMux) {
	s.announcementFeedRoutes(m)
	s.announcementTargets(m)
	m.HandleFunc("GET /v1/admin/announcements", s.wrap(s.allAnnouncements, "admin"))
	m.HandleFunc("POST /v1/admin/announcements", s.wrap(s.writeAnnouncement, "admin"))
}
func (s *Server) allAnnouncements(q *request) (any, error) {
	rows, err := s.DB.Query(q, "SELECT "+announcementColumns+" FROM localized_announcements ORDER BY pinned DESC,updated DESC,number DESC")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[announcement])
}
func loadAnnouncement(ctx context.Context, db channelReader, id string) (a announcement, err error) {
	err = db.QueryRow(ctx, "SELECT "+announcementColumns+" FROM localized_announcements WHERE id=$1", id).Scan(&a.ID, &a.Number, &a.Title, &a.Body, &a.TitleEN, &a.BodyEN, &a.Revision, &a.Locale, &a.Published, &a.Pinned, &a.Starts, &a.Ends, &a.Updated, &a.Round, &a.Policy)
	return
}
func (a announcement) live(now int64) bool {
	return a.Published && a.Starts <= now && (a.Ends == 0 || a.Ends > now)
}
func (a *announcement) normalize() bool {
	a.Title = strings.TrimSpace(a.Title)
	a.Body = strings.TrimSpace(a.Body)
	a.TitleEN = strings.TrimSpace(a.TitleEN)
	a.BodyEN = strings.TrimSpace(a.BodyEN)
	if a.Locale == "" {
		a.Locale = "zh"
	}
	p := &a.Policy
	if p.Level == "" {
		p.Level = "normal"
	}
	if p.Platforms == nil {
		p.Platforms = []string{}
	}
	if !p.validateTarget() || !p.validateDelivery() || !slices.Contains([]string{"normal", "important", "urgent", "maintenance", "marketing"}, p.Level) ||
		(!p.Site && !p.Member && !p.App) || (!p.App && len(p.Platforms) > 0) || !uniqueValues(p.Platforms) {
		return false
	}
	for _, os := range p.Platforms {
		if !slices.Contains([]string{"ios", "android", "macos", "windows", "linux", "tvos"}, os) {
			return false
		}
	}
	return shortName.MatchString(a.ID) && a.Revision >= 0 && a.Title != "" && a.Body != "" && len(a.Title) <= 180 && len(a.Body) <= 4800 && len(a.TitleEN) <= 180 && len(a.BodyEN) <= 4800 && (a.Locale == "zh" || a.Locale == "en") && a.Starts >= 0 && a.Starts <= 253402300799 && a.Ends >= 0 && a.Ends <= 253402300799 && (a.Ends == 0 || a.Ends > a.Starts)
}
func (s *Server) writeAnnouncement(q *request) (any, error) {
	var edit announcementUpdate
	if q.decode(&edit) != nil || !shortName.MatchString(edit.Article.ID) {
		return nil, bad
	}
	a := edit.Article
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		now := time.Now().Unix()
		var prev announcement
		if a.Revision != 0 {
			var rev int64
			err := tx.QueryRow(q, "SELECT revision FROM articles WHERE id=$1 AND kind='notice' AND NOT ann_deleted AND private_owner='' FOR UPDATE", a.ID).Scan(&rev)
			if errors.Is(err, pgx.ErrNoRows) || err == nil && rev != a.Revision {
				return conflict
			}
			if err != nil {
				return err
			}
			prev, err = loadAnnouncement(q, tx, a.ID)
			if err != nil {
				return err
			}
		} else if edit.Action != "publish" && edit.Action != "draft" {
			return bad
		}
		switch edit.Action {
		case "draft":
			a.Published = false
		case "publish":
			a.Published = true
		case "pin":
			a = prev
			a.Pinned = !a.Pinned
		case "hide", "remove":
			a = prev
			a.Published = false
		case "again":
			if !prev.live(now) {
				return conflict
			}
			a = prev
		default:
			return bad
		}
		if a.Published && (edit.Action == "publish" || edit.Action == "again") {
			if a.Starts == 0 || a.Starts <= now && (edit.Action == "again" || !prev.live(now)) {
				a.Starts = now
			}
			if a.Ends != 0 && a.Ends <= now {
				return bad
			}
		}
		if (edit.Action == "publish" || edit.Action == "draft") && !a.normalize() {
			return bad
		}
		if edit.Action == "publish" || edit.Action == "draft" || edit.Action == "again" {
			if err := a.Policy.refs(q, tx); err != nil {
				return err
			}
		}
		a.Number = prev.Number
		a.Round = prev.Round
		if a.Published && (!prev.Published || edit.Action == "again" || edit.Action == "publish" && (!prev.live(now) && prev.Starts <= now || prev.live(now) && a.Starts > now)) {
			a.Round++
		}
		a.Revision++
		a.Updated = now
		p := a.Policy
		audience := "all"
		if !p.App {
			audience = "web"
		} else if !p.Site && !p.Member {
			audience = "app"
		}
		if prev.Revision == 0 {
			err := tx.QueryRow(q, `INSERT INTO articles(id,kind,title,body,published,revision,updated,locale,audience,starts,ann_live,ann_pinned,ann_ends,ann_policy,ann_round,ann_title_en,ann_body_en)
   VALUES($1,'notice',$2,$3,false,1,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14) ON CONFLICT DO NOTHING RETURNING ann_no`, a.ID, a.Title, a.Body, now, a.Locale, audience, a.Starts, a.Published, a.Pinned, a.Ends, p, a.Round, a.TitleEN, a.BodyEN).Scan(&a.Number)
			if errors.Is(err, pgx.ErrNoRows) {
				return conflict
			}
			if err != nil {
				return err
			}
		} else {
			if _, err := tx.Exec(q, "SET LOCAL fastcat.announcement_editor='active'"); err != nil {
				return err
			}
			if tag, err := tx.Exec(q, `UPDATE articles SET title=$2,body=$3,published=false,updated=$4,locale=$5,audience=$6,starts=$7,ann_live=$8,ann_pinned=$9,ann_ends=$10,ann_policy=$11,ann_round=$12,revision=$13,ann_deleted=$14,ann_title_en=$15,ann_body_en=$16 WHERE id=$1`, a.ID, a.Title, a.Body, now, a.Locale, audience, a.Starts, a.Published, a.Pinned, a.Ends, p, a.Round, a.Revision, edit.Action == "remove", a.TitleEN, a.BodyEN); err != nil {
				return err
			} else if tag.RowsAffected() != 1 {
				return conflict
			}
		}
		if err := scheduleAnn(q, tx, a, prev, now); err != nil {
			return err
		}
		edit.Article = a
		if _, err := tx.Exec(q, "INSERT INTO article_edits(id,revision,data,actor) VALUES($1,$2,$3,$4)", a.ID, a.Revision, edit, q.staff.ID); err != nil {
			return err
		}
		if edit.Action != "draft" && edit.Action != "pin" {
			q.task = &taskContext{Reference: a.ID, State: "saved"}
			if a.Published && a.Starts > now {
				q.task.State = "scheduled"
			}
		}
		_, err := tx.Exec(q, "UPDATE audit_events SET target=$2,reason=$3 WHERE id=$1", q.auditID, a.ID, edit.Action)
		return err
	})
	return a, err
}
