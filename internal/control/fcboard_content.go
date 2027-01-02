package control

import (
	"fmt"
	"github.com/jackc/pgx/v5"
	"sort"
	"strings"
)

type FCBoardArticle struct {
	ID         int64  `json:"id"`
	Kind       string `json:"kind"`
	Locale     string `json:"language"`
	Category   string `json:"category"`
	CategoryEN string `json:"category_en"`
	Title      string `json:"title"`
	TitleEN    string `json:"title_en"`
	Body       string `json:"body"`
	BodyEN     string `json:"body_en"`
	Visible    bool   `json:"show"`
	Rank       int64  `json:"sort"`
	Image      string `json:"img_url"`
	Tags       string `json:"tags"`
	Created    int64  `json:"created_at"`
	Updated    int64  `json:"updated_at"`
}
type FCBoardTicket struct {
	ID       int64            `json:"id"`
	User     int64            `json:"user_id"`
	Subject  string           `json:"subject"`
	Level    int              `json:"level"`
	Status   int              `json:"status"`
	Reply    int              `json:"reply_status"`
	Created  int64            `json:"created_at"`
	Updated  int64            `json:"updated_at"`
	Messages []FCBoardMessage `json:"message"`
}
type FCBoardMessage struct {
	ID      int64  `json:"id"`
	User    int64  `json:"user_id"`
	Text    string `json:"message"`
	At      int64  `json:"created_at"`
	Updated int64  `json:"updated_at"`
}

func fcPlainArticle(v FCBoardArticle) bool {
	for _, s := range []string{v.Title, v.TitleEN, v.Body, v.BodyEN, v.Category, v.CategoryEN} {
		if strings.ContainsAny(s, "<>") || strings.Contains(s, "{{") || strings.Contains(s, "](") || strings.Contains(strings.ToLower(s), "javascript:") {
			return false
		}
	}
	return v.Image == "" && (v.Locale == "zh-CN" || v.Locale == "zh" || v.Locale == "en" || v.Kind == "notice")
}
func (job *fcImport) importContent() error {
	g := job.data.Community
	if g == nil {
		return nil
	}
	if _, err := job.tx.Exec(job, "SET LOCAL fastcat.announcement_editor='active'"); err != nil {
		return err
	}
	seenArticles := make(map[string]bool)
	for _, v := range g.Articles {
		if v.ID <= 0 || v.Kind != "guide" && v.Kind != "notice" || !fcText(v.Title, 180) || strings.TrimSpace(v.Title) == "" || !fcText(v.TitleEN, 180) || !fcText(v.Category, 96) || !fcText(v.CategoryEN, 96) ||
			strings.TrimSpace(v.Body) == "" || len(v.Body) > 1<<20 || len(v.BodyEN) > 1<<20 || v.Created <= 0 || v.Updated < v.Created || v.Updated > job.data.Captured {
			job.report.issue(v.ID, "invalid_legacy_article")
			continue
		}
		locale := "zh"
		if strings.HasPrefix(v.Locale, "en") {
			locale = "en"
		}
		kind := byte('n')
		if v.Kind == "guide" {
			kind = 'g'
			if v.Category != "" {
				if _, e := job.tx.Exec(job, `INSERT INTO guide_categories(name,position) SELECT $1,coalesce(max(position),0)+1 FROM guide_categories ON CONFLICT DO NOTHING`, v.Category); e != nil {
					return e
				}
			}
		}
		aid := fcCatalogKey(job.data.Source, kind, v.ID)
		if v.ID >= fcMaxValue || seenArticles[aid] {
			job.report.issue(v.ID, "duplicate_article")
			continue
		}
		seenArticles[aid] = true
		number := "guide_no"
		if v.Kind == "notice" {
			number = "ann_no"
		}
		// The original pages required login. Never silently publish an imported
		// article on the anonymous website, generate a new run or send reminders.
		var revision int64
		e := job.tx.QueryRow(job, `INSERT INTO articles(id,kind,title,body,published,revision,updated,locale,audience,starts,
        ann_title_en,ann_body_en,category,guide_position,`+number+`)
        VALUES($1,$2,$3,$4,false,1,$5,$6,'app',$7,$8,$9,$10,$11,$12)
        ON CONFLICT (`+number+`) WHERE `+number+` IS NOT NULL DO UPDATE SET
        title=excluded.title,body=excluded.body,published=false,revision=articles.revision+1,
        updated=excluded.updated,locale=excluded.locale,audience='app',starts=excluded.starts,
        ann_title_en=excluded.ann_title_en,ann_body_en=excluded.ann_body_en,category=excluded.category,
        guide_position=excluded.guide_position,ann_live=NULL,ann_deleted=false,ann_pinned=false,ann_ends=0,ann_policy=NULL
        WHERE $13 AND articles.kind=excluded.kind RETURNING id,revision`, aid, v.Kind, v.Title, v.Body, v.Updated, locale, v.Created, v.TitleEN, v.BodyEN, v.Category, v.Rank, v.ID, job.data.DataOnly).Scan(&aid, &revision)
		if e == pgx.ErrNoRows {
			job.report.issue(v.ID, "duplicate_article")
			continue
		}
		if e != nil {
			return e
		}
		if revision > 1 {
			job.report.ReplacedArticles++
		}
		if _, e := job.tx.Exec(job, "INSERT INTO fcboard_articles VALUES($1,$2,$3,$4,$5)", job.data.Source, v.ID, v.Kind, aid, v); e != nil {
			return e
		}
		job.report.Articles++
		if v.Visible && !fcPlainArticle(v) {
			job.report.ReviewArticles++
		}
	}
	// One native thread per owner. Retain original ticket boundaries as rounds,
	// without assigning a real operator account to historical replies.
	staff := map[int64]bool{}
	for _, u := range job.data.Users {
		staff[u.ID] = u.Staff || u.Admin
	}
	threads := map[int64][]FCBoardTicket{}
	messages := map[int64]bool{}
	seen := map[int64]bool{}
	for _, v := range g.Tickets {
		if v.ID < 1 || seen[v.ID] || job.accounts[v.User] == "" || !fcText(v.Subject, 512) || strings.TrimSpace(v.Subject) == "" || v.Status < 0 || v.Status > 1 ||
			v.Level < 0 || v.Level > 2 || v.Reply < 0 || v.Reply > 1 || v.Created <= 0 || v.Created > v.Updated || v.Updated > job.data.Captured || len(v.Messages) == 0 && (!job.data.DataOnly || v.Status != 1) {
			job.report.issue(v.ID, "invalid_legacy_ticket")
			continue
		}
		seen[v.ID] = true
		v.Messages = append([]FCBoardMessage{}, v.Messages...)
		sort.Slice(v.Messages, func(i, j int) bool {
			if v.Messages[i].At != v.Messages[j].At {
				return v.Messages[i].At < v.Messages[j].At
			}
			return v.Messages[i].ID < v.Messages[j].ID
		})
		for _, m := range v.Messages {
			if m.ID < 1 || messages[m.ID] || m.User != v.User && !staff[m.User] && (!job.data.DataOnly || v.Status != 1 || m.User < 1) || m.At < v.Created || m.At > v.Updated ||
				m.Updated < m.At || m.Updated > job.data.Captured || strings.TrimSpace(m.Text) == "" || len(m.Text) > 64<<10 {
				job.report.issue(m.ID, "invalid_ticket_message")
				continue
			}
			messages[m.ID] = true
		}
		threads[v.User] = append(threads[v.User], v)
	}
	if len(job.report.Issues) > 0 {
		return nil
	}
	for n, rows := range threads {
		sort.Slice(rows, func(i, j int) bool {
			if rows[i].Created != rows[j].Created {
				return rows[i].Created < rows[j].Created
			}
			return rows[i].ID < rows[j].ID
		})
		owner, thread := job.accounts[n], id()
		last := rows[len(rows)-1]
		_, e := job.tx.Exec(job, `INSERT INTO support_threads(id,account_id,closed,latest,desk_subject,round_no,created)
     VALUES($1,$2,$3,$4,$5,$6,to_timestamp($7))`, thread, owner, last.Status == 1, last.Updated, last.Subject, len(rows), rows[0].Created)
		if e != nil {
			return e
		}
		var seq, staffSeen int64
		for i, v := range rows {
			if v.Status == 0 && i != len(rows)-1 {
				job.report.issue(v.ID, "ambiguous_open_ticket")
				continue
			}
			round := i + 1
			history := v
			history.Messages = nil // message data is stored once, in support_messages.
			if _, e = job.tx.Exec(job, "INSERT INTO fcboard_tickets VALUES($1,$2,$3,$4,$5,$6)", job.data.Source, v.ID, owner, thread, round, history); e != nil {
				return e
			}
			job.report.Tickets++
			var human, closed int64
			for _, m := range v.Messages {
				byStaff := m.User != n
				actor, sender := owner, "用户"
				if byStaff {
					actor = fmt.Sprintf("legacy/staff/%d", m.User)
					sender = "客服"
					if !staff[m.User] {
						sender = "历史回复"
					}
					if human == 0 {
						human = m.At
					}
				}
				if e = job.tx.QueryRow(job, `INSERT INTO support_messages(thread_id,actor,from_staff,sender,body,op_key,fingerprint,created,round_no)
             VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9) RETURNING seq`, thread, actor, byStaff, sender, m.Text, fmt.Sprintf("fcboard-%d", m.ID), digest(m), m.At, round).Scan(&seq); e != nil {
					return e
				}
				job.report.Messages++
				if v.Status == 1 || byStaff {
					staffSeen = seq
				}
			}
			if v.Status == 1 {
				closed = v.Updated
			}
			if _, e = job.tx.Exec(job, `INSERT INTO support_rounds(thread_id,round_no,channel,started,first_human,ended)
          VALUES($1,$2,'member',$3,$4,$5)`, thread, round, v.Created, human, closed); e != nil {
				return e
			}
		}
		if _, e = job.tx.Exec(job, "UPDATE support_threads SET member_seen=$2,staff_seen=$3 WHERE id=$1", thread, seq, staffSeen); e != nil {
			return e
		}
	}
	return nil
}
