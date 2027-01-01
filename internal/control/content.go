package control

import (
	"errors"
	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
	"net/http"
	"sort"
	"strings"
	"time"
	"unicode"
)

const contentSchema = `CREATE TABLE IF NOT EXISTS support_reply_categories(name text PRIMARY KEY);
CREATE TABLE IF NOT EXISTS guide_categories(name text PRIMARY KEY);
CREATE TABLE IF NOT EXISTS articles (
 id text PRIMARY KEY, kind text NOT NULL CHECK(kind IN ('notice','guide','reply')),
 title text NOT NULL, body text NOT NULL, published boolean NOT NULL,
 revision bigint NOT NULL, updated bigint NOT NULL);
 ALTER TABLE guide_categories ADD COLUMN IF NOT EXISTS position bigint;
 ALTER TABLE articles ADD COLUMN IF NOT EXISTS guide_position bigint;
 CREATE SEQUENCE IF NOT EXISTS guide_numbers;
 ALTER TABLE articles ADD COLUMN IF NOT EXISTS guide_no bigint;
 CREATE UNIQUE INDEX IF NOT EXISTS guide_number_idx ON articles(guide_no) WHERE guide_no IS NOT NULL;
 WITH numbered AS MATERIALIZED (SELECT id,nextval('guide_numbers') AS n FROM articles WHERE kind='guide' AND guide_no IS NULL ORDER BY updated,id)
 UPDATE articles a SET guide_no=n FROM numbered WHERE a.id=numbered.id;
 WITH ranked AS (SELECT name,row_number() OVER(ORDER BY name) n FROM guide_categories WHERE position IS NULL)
 UPDATE guide_categories c SET position=n FROM ranked WHERE c.name=ranked.name;
 UPDATE articles SET guide_position=guide_no WHERE kind='guide' AND guide_position IS NULL;
 CREATE TABLE IF NOT EXISTS article_edits (
 id text NOT NULL REFERENCES articles, revision bigint NOT NULL, data jsonb NOT NULL, actor text NOT NULL,
 PRIMARY KEY(id,revision));
 CREATE TABLE IF NOT EXISTS support_reply_usage(article_id text PRIMARY KEY REFERENCES articles,uses bigint NOT NULL CHECK(uses>=0));`

func (s *Server) contentRoutes(m *http.ServeMux) {
	s.announcementRoutes(m)
	s.referenceRoutes(m)
	m.HandleFunc("GET /v1/admin/content/guide-order", s.wrap(s.guideOrder, "admin"))
	m.HandleFunc("POST /v1/admin/content/guide-order", s.wrap(s.guideOrder, "admin"))
	m.HandleFunc("GET /v1/admin/content/guide-categories", s.wrap(s.articleCategories, "admin"))
	m.HandleFunc("GET /v1/admin/support/reply-categories", s.wrap(s.articleCategories, "admin"))
	m.HandleFunc("POST /v1/admin/content/guide-categories", s.wrap(s.articleCategories, "admin"))
	m.HandleFunc("POST /v1/admin/support/reply-categories", s.wrap(s.articleCategories, "admin"))
	m.HandleFunc("GET /v1/public/content", s.wrap(s.articles, "public"))
	m.HandleFunc("GET /v1/admin/content", s.wrap(s.articles, "admin"))
	m.HandleFunc("GET /v1/admin/content/notice", s.wrap(s.articles, "admin"))
	m.HandleFunc("GET /v1/admin/content/guide", s.wrap(s.articles, "admin"))
	m.HandleFunc("POST /v1/admin/content", s.wrap(s.editArticle, "admin"))
	m.HandleFunc("GET /v1/admin/support/replies", s.wrap(s.articles, "admin"))
	m.HandleFunc("POST /v1/admin/support/replies", s.wrap(s.editArticle, "admin"))
	m.HandleFunc("POST /v1/admin/support/suggest", s.wrap(s.suggest, "admin"))
}

func (s *Server) articleCategories(q *request) (any, error) {
	guide := q.r.URL.Path == "/v1/admin/content/guide-categories"
	if q.r.Method == "POST" {
		var in struct{ Name string }
		if q.decode(&in) != nil {
			return nil, bad
		}
		name := strings.TrimSpace(in.Name)
		if name == "" || name == "未分类" || name == "所有分类" || len(name) > 96 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
			return nil, bad
		}
		statement := "INSERT INTO support_reply_categories(name) VALUES($1) ON CONFLICT DO NOTHING"
		if guide {
			statement = "INSERT INTO guide_categories(name,position) SELECT $1,coalesce(max(position),0)+1 FROM guide_categories ON CONFLICT DO NOTHING"
		}
		_, err := s.DB.Exec(q, statement, name)
		if err == nil && !guide {
			_, _ = s.DB.Exec(q, "SELECT pg_notify('fcp_chat','replies')")
		}
		return true, err
	}
	if guide {
		rows, err := s.DB.Query(q, "SELECT name FROM guide_categories ORDER BY position,name")
		if err != nil {
			return nil, err
		}
		return pgx.CollectRows(rows, pgx.RowTo[string])
	}
	rows, err := s.DB.Query(q, "SELECT name FROM support_reply_categories UNION SELECT coalesce(nullif(category,''),'未分类') FROM articles WHERE kind='reply' AND (private_owner='' OR private_owner=$1) ORDER BY name", q.staff.ID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

const articleFields = "id,kind,title,body,coalesce(ann_live,published),revision,updated,locale,audience,starts,ann_title_en,ann_body_en"

func (s *Server) articles(q *request) (any, error) {
	scope := q.r.PathValue("audience")
	if scope == "" {
		scope = "app"
	}
	if scope != "app" && scope != "web" {
		return nil, bad
	}
	cols := articleFields + ",''"
	filter := "kind IN ('notice','guide') AND published AND starts<=$2 AND audience IN ('all','" + scope + "')"
	// Older clients can fetch public, unrestricted articles only.
	if scope == "web" {
		filter += " OR (kind='notice' AND ann_live AND ann_policy->>'site'='true' AND starts<=$2 AND (ann_ends=0 OR ann_ends>$2))"
	} else {
		filter += " OR (kind='notice' AND ann_live AND ann_policy->>'site'='true' AND ann_policy->>'app'='true' AND jsonb_array_length(ann_policy->'platforms')=0 AND starts<=$2 AND (ann_ends=0 OR ann_ends>$2))"
	}
	if q.staff.ID != "" {
		cols = articleFields + ",coalesce((SELECT name FROM article_edits e JOIN staff s ON s.id=e.actor WHERE e.id=articles.id AND e.revision=articles.revision),'')"
	}
	if q.r.Pattern == "GET /v1/admin/support/replies" {
		filter = "kind='reply'"
	} else if q.staff.ID != "" {
		filter = "kind IN ('notice','guide')"
		if q.staff.HasRole("manager") {
			filter = "true"
		} else if q.staff.Role == "support" {
			filter = "kind='notice'"
		}
	}
	switch q.r.Pattern {
	case "GET /v1/admin/content/notice":
		filter = "(" + filter + ") AND kind='notice'"
	case "GET /v1/admin/content/guide":
		filter = "(" + filter + ") AND kind='guide'"
	}
	cols += ",category,private_owner<>''"
	order := "ann_pinned DESC,updated DESC,id LIMIT 150"
	if q.staff.ID == "" || q.r.Pattern == "GET /v1/admin/content/guide" {
		order = "(kind='notice') DESC,ann_pinned DESC,(SELECT position FROM guide_categories c WHERE c.name=articles.category) NULLS LAST,guide_position NULLS LAST,guide_no,updated DESC,id"
	}
	args := []any{q.staff.ID}
	if q.staff.ID == "" && q.r.Pattern != "GET /v1/admin/support/replies" {
		args = append(args, time.Now().Unix())
	}
	rows, e := s.DB.Query(q, "SELECT "+cols+" FROM articles WHERE ("+filter+") AND NOT ann_deleted AND (private_owner='' OR private_owner=$1) ORDER BY "+order, args...)
	if e != nil {
		return nil, e
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[api.Article])
}
func (s *Server) editArticle(q *request) (any, error) {
	var in struct {
		api.Article
		ConfirmReferences string `json:"confirm_references,omitempty"`
	}
	if q.decode(&in) != nil {
		return nil, bad
	}
	v := in.Article
	if !shortName.MatchString(v.ID) || v.Revision < 0 ||
		(v.Kind != "notice" && v.Kind != "guide" && v.Kind != "reply") || len(v.Title) > 180 || (v.Kind != "guide" && len(v.Body) > 4800) || (v.Kind != "reply" && strings.TrimSpace(v.Title) == "") || strings.TrimSpace(v.Body) == "" {
		return nil, bad
	}
	if q.r.Pattern == "POST /v1/admin/support/replies" {
		if v.Kind != "reply" {
			return nil, forbidden
		}
	} else if q.staff.Role == "support" && v.Kind != "notice" {
		return nil, forbidden
	} else if v.Kind == "reply" && !q.staff.HasRole("manager") {
		return nil, forbidden
	}
	if v.Kind == "reply" && strings.TrimSpace(v.Title) == "" {
		r := []rune(strings.Join(strings.Fields(v.Body), " "))
		if len(r) > 28 {
			r = append(r[:28], '…')
		}
		v.Title = string(r)
	}
	if v.Locale == "" {
		v.Locale = "zh"
	}
	if v.Audience == "" {
		v.Audience = "all"
	}
	if v.Starts < 0 || (v.Audience != "app" && v.Audience != "web" && v.Audience != "all") || (v.Locale != "zh" && v.Locale != "en") {
		return nil, bad
	}
	v.Category = strings.TrimSpace(v.Category)
	if len(v.Category) > 96 || (v.Kind != "reply" && v.Personal) || (v.Kind == "notice" && v.Category != "") {
		return nil, bad
	}
	owner := ""
	if v.Personal {
		owner = q.staff.ID
	}
	v.Editor = q.staff.Name
	v.Title = strings.TrimSpace(v.Title)
	v.Body = strings.TrimSpace(v.Body)
	v.Updated = time.Now().Unix()
	e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		var changed int64
		var position int64
		if v.Kind == "guide" {
			if _, err := tx.Exec(q, "LOCK TABLE guide_categories IN EXCLUSIVE MODE"); err != nil {
				return err
			}
			if err := tx.QueryRow(q, "SELECT coalesce(max(guide_position),0)+1 FROM articles WHERE kind='guide' AND category=$1", v.Category).Scan(&position); err != nil {
				return err
			}
		}
		if v.Kind == "guide" && v.Category != "" {
			var exists bool
			if err := tx.QueryRow(q, "SELECT EXISTS (SELECT 1 FROM guide_categories WHERE name=$1)", v.Category).Scan(&exists); err != nil {
				return err
			}
			if !exists {
				return bad
			}
		}
		if v.Kind == "guide" && v.Revision != 0 && (!v.Published || v.Audience == "app" || v.Starts > v.Updated) {
			var live bool
			err := tx.QueryRow(q, "SELECT ("+publicGuide+") FROM articles WHERE id=$1 FOR UPDATE", v.ID).Scan(&live)
			if err == pgx.ErrNoRows {
				return conflict
			}
			if err != nil {
				return err
			}
			if live {
				impact, err := guideImpact(q, tx, v.ID)
				if err != nil {
					return err
				}
				if impact.Active > 0 && in.ConfirmReferences != impact.Revision {
					return conflict
				}
			}
		}
		if v.Kind == "reply" && v.Published {
			for _, m := range guideLink.FindAllStringSubmatch(v.Body, -1) {
				var k string
				err := tx.QueryRow(q, "SELECT id FROM articles WHERE guide_no::text=$1 AND "+publicGuide+" FOR SHARE", m[1]).Scan(&k)
				if err == pgx.ErrNoRows {
					return conflict
				}
				if err != nil {
					return err
				}
			}
		}
		if v.Revision == 0 {
			tag, e := tx.Exec(q, `INSERT INTO articles(id,kind,title,body,published,revision,updated,locale,audience,starts,category,private_owner,guide_no,guide_position) VALUES($1,$2,$3,$4,$5,1,$6,$7,$8,$9,$10,$11,CASE WHEN $2='guide' THEN nextval('guide_numbers') END,$12) ON CONFLICT DO NOTHING`, v.ID, v.Kind, v.Title, v.Body, v.Published, v.Updated, v.Locale, v.Audience, v.Starts, v.Category, owner, position)
			if e != nil {
				return e
			}
			changed = tag.RowsAffected()
		} else {
			tag, e := tx.Exec(q, `UPDATE articles SET title=$2,body=$3,published=$4,revision=revision+1,updated=$5,locale=$8,audience=$9,starts=$10,guide_position=CASE WHEN category<>$11 THEN $13 ELSE guide_position END,category=$11 WHERE id=$1 AND revision=$6 AND kind=$7 AND private_owner=$12 AND ann_live IS NULL AND NOT ann_deleted`, v.ID, v.Title, v.Body, v.Published, v.Updated, v.Revision, v.Kind, v.Locale, v.Audience, v.Starts, v.Category, owner, position)
			if e != nil {
				return e
			}
			changed = tag.RowsAffected()
		}
		if changed != 1 {
			return conflict
		}
		v.Revision++
		if _, e := tx.Exec(q, "INSERT INTO article_edits(id,revision,data,actor) VALUES($1,$2,$3,$4)", v.ID, v.Revision, v, q.staff.ID); e != nil {
			return e
		}
		if v.Kind == "reply" {
			if _, err := tx.Exec(q, "SELECT pg_notify('fcp_chat','replies')"); err != nil {
				return err
			}
		}
		op := v.Kind
		if v.Kind == "guide" && v.Published {
			op = "guide-publish"
			q.task = &taskContext{Reference: v.ID, State: "saved"}
		}
		_, e := tx.Exec(q, "UPDATE audit_events SET target=$2,reason=$3 WHERE id=$1", q.auditID, v.ID, op)
		return e
	})
	return v, e
}

// Local retrieval uses titles and two-character runs, including Chinese.
// Return only reviewed responses. No chat transcript is sent to an external model.
func terms(text string) map[string]bool {
	result := map[string]bool{}
	for _, word := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		chars := []rune(word)
		for i := 1; i < len(chars); i++ {
			result[string(chars[i-1:i+1])] = true
		}
	}
	return result
}
func (s *Server) suggest(q *request) (any, error) {
	weights := map[string]int{}
	var v api.Suggest
	if q.decode(&v) != nil {
		return nil, bad
	}
	list := []api.Article{}
	e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if _, e := threadFor(q, tx, v.Thread); e != nil {
			return e
		}
		var text string
		e := tx.QueryRow(q, "SELECT body FROM support_messages WHERE thread_id=$1 AND NOT from_staff ORDER BY seq DESC LIMIT 1", v.Thread).Scan(&text)
		if errors.Is(e, pgx.ErrNoRows) {
			return nil
		}
		if e != nil {
			return e
		}
		search := terms(text)
		rows, e := tx.Query(q, "SELECT "+articleFields+",'' ,category,private_owner<>'' FROM articles WHERE (private_owner='' OR private_owner=$1) AND published AND starts<=extract(epoch FROM now()) AND kind IN ('guide','reply') ORDER BY updated DESC,id LIMIT 200", q.staff.ID)
		if e != nil {
			return e
		}
		docs, e := pgx.CollectRows(rows, pgx.RowToStructByPos[api.Article])
		if e != nil {
			return e
		}

		for _, doc := range docs {
			for word := range terms(doc.Title) {
				if search[word] {
					weights[doc.ID] += 4
				}
			}
			for word := range terms(doc.Body) {
				if search[word] {
					weights[doc.ID]++
				}
			}
			if weights[doc.ID] > 0 {
				list = append(list, doc)
			}
		}
		sort.SliceStable(list, func(i, j int) bool { return weights[list[i].ID] > weights[list[j].ID] })
		if len(list) > 3 {
			list = list[:3]
		}
		return nil
	})
	found := make([]api.Suggestion, len(list))
	for i, doc := range list {
		found[i] = api.Suggestion{Score: weights[doc.ID], Article: doc, CanDraft: s.Drafts != nil && doc.Kind == "guide"}
	}
	return found, e
}
