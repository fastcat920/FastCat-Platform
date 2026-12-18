package control

import (
	"context"
	"errors"
	"strings"
	"time"

	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
)

func (s *Server) changeTicket(q *request) (any, error) {
	var v api.TicketUpdate
	if q.decode(&v) != nil || !shortName.MatchString(v.Key) {
		return nil, bad
	}
	if v.Ticket == "" {
		switch v.Topic {
		case "service", "network", "billing", "account":
		default:
			return nil, bad
		}
	} else if !shortName.MatchString(v.Ticket) || v.Topic != "" || v.Urgent {
		return nil, bad
	}
	var current api.Thread
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		t, e := threadFor(q, tx, v.Thread)
		if e != nil {
			return e
		}
		if !t.Member {
			return forbidden
		}
		current = t
		var matches bool
		e = tx.QueryRow(q, "SELECT fingerprint=$3 FROM ticket_actions WHERE actor=$1 AND op_key=$2", q.staff.ID, v.Key, digest(v)).Scan(&matches)
		if e == nil {
			if !matches {
				return conflict
			}
			return nil
		}
		if !errors.Is(e, pgx.ErrNoRows) {
			return e
		}
		now := time.Now().Unix()
		ticket := v.Ticket
		action := "resolve"
		if ticket == "" {
			if t.Ticket != "" {
				return conflict
			}
			action = "open"
			ticket = id()
			if _, e = tx.Exec(q, "INSERT INTO support_tickets(id,thread_id,topic,urgent,opened,opened_by) VALUES($1,$2,$3,$4,$5,$6)", ticket, t.ID, v.Topic, v.Urgent, now, q.staff.ID); e != nil {
				return e
			}
		} else {
			if t.Ticket != ticket {
				return conflict
			}
			tag, e := tx.Exec(q, "UPDATE support_tickets SET resolved=$1,resolved_by=$2 WHERE id=$3 AND thread_id=$4 AND resolved IS NULL", now, q.staff.ID, ticket, t.ID)
			if e != nil {
				return e
			}
			if tag.RowsAffected() != 1 {
				return conflict
			}
		}
		if _, e = tx.Exec(q, "INSERT INTO ticket_actions(actor,op_key,fingerprint,ticket) VALUES($1,$2,$3,$4)", q.staff.ID, v.Key, digest(v), ticket); e != nil {
			return e
		}
		if _, e = tx.Exec(q, "UPDATE audit_events SET target=$1,reason=$2 WHERE id=$3", ticket, action, q.auditID); e != nil {
			return e
		}
		current, e = threadFor(q, tx, t.ID)
		return e
	})
	return current, err
}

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
			return tx.QueryRow(q, `SELECT title,body FROM articles WHERE published AND id=$1 AND kind='guide' AND revision=$2`, in.Article, in.Revision).Scan(&doc.Title, &doc.Body)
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
