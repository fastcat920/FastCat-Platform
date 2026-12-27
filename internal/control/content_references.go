package control

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strings"

	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
)

const publicGuide = `kind='guide' AND private_owner='' AND audience IN ('all','web')
 AND published AND starts<=extract(epoch FROM now()) AND NOT ann_deleted`

func (s *Server) referenceRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /v1/public/guides/{id}", s.wrap(s.publicGuideDetail, "public"))
	m.HandleFunc("POST /v1/admin/content/guides/search", s.wrap(s.searchArticles, "admin"))
	m.HandleFunc("POST /v1/admin/support/replies/search", s.wrap(s.searchArticles, "admin"))
	m.HandleFunc("POST /v1/admin/support/snippets", s.wrap(s.searchArticles, "admin"))
	m.HandleFunc("GET /v1/admin/content/guides/{id}/references", s.wrap(s.guideReferences, "admin"))
	m.HandleFunc("POST /v1/admin/support/check-links", s.wrap(s.checkLinks, "admin"))
}

func (s *Server) publicGuideDetail(q *request) (any, error) {
	var a api.Article
	err := s.DB.QueryRow(q, "SELECT id,title,body,revision,locale,updated FROM articles WHERE guide_no::text=$1 AND "+publicGuide, q.r.PathValue("id")).Scan(&a.ID, &a.Title, &a.Body, &a.Revision, &a.Locale, &a.Updated)
	if err == pgx.ErrNoRows {
		return nil, api.Error{Code: "not_found"}
	}
	a.Kind = "guide"
	a.Published = true
	return a, err
}

// Only the editor gets drafts. Live snippets never include another seat's
// private replies, app-only guides, scheduled documents or announcements.
func (s *Server) searchArticles(q *request) (any, error) {
	filter := "a.kind='guide'"
	switch q.r.Pattern {
	case "POST /v1/admin/support/replies/search":
		filter = "a.kind='reply'"
	case "POST /v1/admin/support/snippets":
		filter = "(a.kind='reply' AND published AND starts<=extract(epoch FROM now())) OR (" + publicGuide + ")"
	}
	extra := "a.guide_no,"
	ordering := "updated DESC,id"
	if q.r.Pattern == "POST /v1/admin/content/guides/search" {
		extra = "a.guide_no,ARRAY[(SELECT position FROM guide_categories c WHERE c.name=a.category),guide_position] AS sort_key,"
		ordering = "sort_key,guide_no,id"
	}
	source := `SELECT ` + extra + ` a.id,a.title,a.body,a.kind,a.revision,a.updated,a.published,a.starts,a.locale,a.audience,a.category,
 a.private_owner<>'' AS personal,
 coalesce((SELECT name FROM article_edits e JOIN staff s ON s.id=e.actor WHERE e.id=a.id AND e.revision=a.revision),'') AS editor,
 coalesce(u.uses,0) AS uses
 FROM articles a LEFT JOIN support_reply_usage u ON a.id=u.article_id
 WHERE NOT a.ann_deleted AND (a.private_owner='' OR a.private_owner=$2) AND (` + filter + ")"
	return s.searchHistory(q, source, ordering, map[string]filterColumn{
		"query": {"title||' '||body||' '||category", "text"}, "title": {"title", "text"}, "kind": {"kind", "choice"},
		"category": {"coalesce(nullif(category,''),'未分类')", "choice"}, "personal": {"personal", "bool"},
		"locale": {"locale", "choice"}, "audience": {"audience", "choice"}, "published": {"published", "bool"},
		"guide_no": {"guide_no", "number"}, "id": {"id", "text"}, "updated": {"updated", "date"}, "uses": {"uses", "number"},
	}, q.staff.ID)
}

type referenceImpact struct {
	Active   int      `json:"active"`
	Total    int      `json:"total"`
	Titles   []string `json:"titles"`
	Revision string   `json:"revision"`
}

func guideImpact(q *request, db rowsReader, guide string) (referenceImpact, error) {
	v := referenceImpact{Titles: []string{}}
	// Include private references in the warning without disclosing their contents.
	var number string
	if err := db.QueryRow(q, "SELECT guide_no::text FROM articles WHERE id=$1 AND kind='guide' AND NOT ann_deleted", guide).Scan(&number); err != nil {
		if err == pgx.ErrNoRows {
			return v, conflict
		}
		return v, err
	}
	var revisions json.RawMessage
	e := db.QueryRow(q, `SELECT count(*) FILTER (WHERE published),count(*),
 coalesce((array_agg(title ORDER BY id) FILTER (WHERE $2 AND private_owner=''))[1:12],'{}'),
 coalesce(jsonb_agg(jsonb_build_array(id,revision) ORDER BY id),'[]')
 FROM articles WHERE kind='reply' AND NOT ann_deleted AND body ~ $1`,
		`/#/site\?guide=`+regexp.QuoteMeta(number)+`([^a-zA-Z0-9_-]|$)`, q.staff.HasRole("manager")).Scan(&v.Active, &v.Total, &v.Titles, &revisions)
	v.Revision = digest([]any{guide, revisions})
	return v, e
}
func (s *Server) guideReferences(q *request) (any, error) {
	k := q.r.PathValue("id")
	if !shortName.MatchString(k) {
		return nil, bad
	}
	return guideImpact(q, s.DB, k)
}

var guideLink = regexp.MustCompile(`/#/site\?guide=([a-zA-Z0-9_-]+)`)
var downloadLink = regexp.MustCompile(`/v1/public/downloads/([a-zA-Z0-9_-]+)/([a-zA-Z0-9_-]+)`)

// Resolve only known platform references. Never fetch an editor-supplied URL.
func (s *Server) linkWarnings(q *request, body string) ([]string, error) {
	warnings := []string{}
	var ids []string
	for _, m := range guideLink.FindAllStringSubmatch(body, -1) {
		ids = append(ids, m[1])
	}
	if len(ids) > 0 {
		var missing []string
		e := s.DB.QueryRow(q, "SELECT ARRAY(SELECT DISTINCT k FROM unnest($1::text[]) k WHERE NOT EXISTS(SELECT 1 FROM articles WHERE guide_no::text=k AND "+publicGuide+") ORDER BY k)", ids).Scan(&missing)
		if e != nil {
			return nil, e
		}
		for _, k := range missing {
			warnings = append(warnings, "文档未在官网发布或已下架 · "+k)
		}
	}
	files := downloadLink.FindAllStringSubmatch(body, -1)
	if len(files) > 0 {
		list, err := s.publicFiles(q)
		if err != nil {
			return nil, err
		}
		seen := map[string]bool{}
		for _, f := range list {
			for _, a := range f.Artifacts {
				seen[f.Platform+"/"+a.Arch] = true
			}
		}
		for _, m := range files {
			k := m[1] + "/" + m[2]
			if !seen[k] {
				warnings = append(warnings, "暂无全量下载 · "+k)
				seen[k] = true
			}
		}
	}
	return warnings, nil
}
func (s *Server) checkLinks(q *request) (any, error) {
	var in struct {
		Body string `json:"body"`
	}
	if q.decode(&in) != nil || strings.ContainsRune(in.Body, 0) {
		return nil, bad
	}
	return s.linkWarnings(q, in.Body)
}

// Persist attribution only once, in the message transaction after its idempotency check.
func trackReply(q *request, tx pgx.Tx, ref string, revision int64, text string) error {
	if ref == "" && revision == 0 {
		return nil
	}
	if q.staff.ID == "" || !shortName.MatchString(ref) || revision < 1 {
		return forbidden
	}
	var body string
	err := tx.QueryRow(q, `SELECT body FROM articles WHERE kind='reply' AND id=$1 AND revision=$2 AND (private_owner='' OR private_owner=$3)
 AND NOT ann_deleted AND published AND starts<=extract(epoch FROM now()) FOR SHARE`, ref, revision, q.staff.ID).Scan(&body)
	if err == pgx.ErrNoRows {
		return conflict
	}
	if err != nil {
		return err
	}
	if body != strings.TrimSpace(text) {
		return conflict
	}
	for _, m := range guideLink.FindAllStringSubmatch(body, -1) {
		var k string
		err := tx.QueryRow(q, "SELECT id FROM articles WHERE guide_no::text=$1 AND "+publicGuide+" FOR SHARE", m[1]).Scan(&k)
		if err == pgx.ErrNoRows {
			return conflict
		}
		if err != nil {
			return err
		}
	}
	_, err = tx.Exec(q, `INSERT INTO support_reply_usage(article_id,uses) VALUES($1,1) ON CONFLICT(article_id) DO UPDATE SET uses=support_reply_usage.uses+1`, ref)
	return err
}
