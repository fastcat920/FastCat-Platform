package control

import (
	"context"
	"strings"

	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
)

// Drafts can only receive published help material. A user message, sender,
// account, image or private shortcut is never a model input.
type ReplyWriter interface {
	Compose(context.Context, string, string) (string, error)
}

func (s *Server) draft(q *request) (any, error) {
	var in api.DraftRequest
	if q.decode(&in) != nil || in.Revision < 1 || !shortName.MatchString(in.Article) {
		return nil, bad
	}
	if s.Drafts == nil {
		return nil, forbidden
	}
	if !s.throttle(q.r, "draft-"+q.staff.ID, 20) {
		return nil, api.Error{Code: "retry_later"}
	}
	load := func() (api.Article, error) {
		var doc api.Article
		e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
			if _, e := threadFor(q, tx, in.Thread); e != nil {
				return e
			}
			return tx.QueryRow(q, `SELECT title,body FROM articles WHERE published AND starts<=extract(epoch FROM now()) AND id=$1 AND kind='guide' AND revision=$2`, in.Article, in.Revision).Scan(&doc.Title, &doc.Body)
		})
		return doc, e
	}
	doc, e := load()
	if e != nil {
		return nil, e
	}
	reply, e := s.Drafts.Compose(q, doc.Title, doc.Body)
	if e != nil || strings.TrimSpace(reply) == "" || len(reply) > 3000 {
		return nil, api.Error{Code: "unavailable"}
	}
	// The employee may have returned the chat while the writer was running.
	if _, e = load(); e != nil {
		return nil, e
	}
	return map[string]string{"text": strings.TrimSpace(reply)}, nil
}
