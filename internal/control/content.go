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

const contentSchema = `CREATE TABLE IF NOT EXISTS articles (
 id text PRIMARY KEY, kind text NOT NULL CHECK(kind IN ('notice','guide','reply')),
 title text NOT NULL, body text NOT NULL, published boolean NOT NULL,
 revision bigint NOT NULL, updated bigint NOT NULL);
 CREATE TABLE IF NOT EXISTS article_edits (
 id text NOT NULL REFERENCES articles, revision bigint NOT NULL, data jsonb NOT NULL, actor text NOT NULL,
 PRIMARY KEY(id,revision));`

func (s *Server) contentRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /v1/public/content", s.wrap(s.articles, "public"))
	m.HandleFunc("GET /v1/admin/content", s.wrap(s.articles, "admin"))
	m.HandleFunc("POST /v1/admin/content", s.wrap(s.editArticle, "admin"))
	m.HandleFunc("POST /v1/admin/support/suggest", s.wrap(s.suggest, "admin"))
}

const articleFields = "id,kind,title,body,published,revision,updated"

func (s *Server) articles(q *request) (any, error) {
	rows, e := s.DB.Query(q, "SELECT "+articleFields+" FROM articles WHERE $1 OR (kind IN ('notice','guide') AND published) ORDER BY updated DESC,id LIMIT 150", q.staff.ID != "")
	if e != nil {
		return nil, e
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[api.Article])
}
func (s *Server) editArticle(q *request) (any, error) {
	var v api.Article
	if q.decode(&v) != nil || !shortName.MatchString(v.ID) || v.Revision < 0 ||
		(v.Kind != "notice" && v.Kind != "guide" && v.Kind != "reply") || len(v.Title) > 180 || len(v.Body) > 4800 || strings.TrimSpace(v.Title) == "" || strings.TrimSpace(v.Body) == "" {
		return nil, bad
	}
	v.Title = strings.TrimSpace(v.Title)
	v.Body = strings.TrimSpace(v.Body)
	v.Updated = time.Now().Unix()
	e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		var changed int64
		if v.Revision == 0 {
			tag, e := tx.Exec(q, `INSERT INTO articles(id,kind,title,body,published,revision,updated) VALUES($1,$2,$3,$4,$5,1,$6) ON CONFLICT DO NOTHING`, v.ID, v.Kind, v.Title, v.Body, v.Published, v.Updated)
			if e != nil {
				return e
			}
			changed = tag.RowsAffected()
		} else {
			tag, e := tx.Exec(q, `UPDATE articles SET title=$2,body=$3,published=$4,revision=revision+1,updated=$5 WHERE id=$1 AND revision=$6 AND kind=$7`, v.ID, v.Title, v.Body, v.Published, v.Updated, v.Revision, v.Kind)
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
		_, e := tx.Exec(q, "UPDATE audit_events SET target=$2 WHERE id=$1", q.auditID, v.ID)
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
		rows, e := tx.Query(q, "SELECT "+articleFields+" FROM articles WHERE published AND kind IN ('guide','reply') ORDER BY updated DESC,id LIMIT 200")
		if e != nil {
			return e
		}
		docs, e := pgx.CollectRows(rows, pgx.RowToStructByPos[api.Article])
		if e != nil {
			return e
		}
		weights := map[string]int{}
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
		found[i] = api.Suggestion{Article: doc, CanDraft: s.Drafts != nil && doc.Kind == "guide"}
	}
	return found, e
}
