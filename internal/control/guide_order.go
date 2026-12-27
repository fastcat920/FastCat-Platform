package control

import (
	"context"
	"github.com/jackc/pgx/v5"
	"strings"
	"time"
	"unicode"
)

type guideGroup struct {
	Name string   `json:"name"`
	IDs  []string `json:"ids"`
}

func guideGroups(q *request, db interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}) ([]guideGroup, error) {
	rows, e := db.Query(q, `SELECT name,ARRAY(SELECT id FROM articles a WHERE kind='guide' AND NOT ann_deleted AND category=c.name ORDER BY guide_position,guide_no,id)
 FROM (SELECT name,position FROM guide_categories UNION ALL SELECT '',NULL WHERE EXISTS(SELECT FROM articles WHERE kind='guide' AND NOT ann_deleted AND category='')) c ORDER BY position NULLS LAST,name`)
	if e != nil {
		return nil, e
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[guideGroup])
}
func (s *Server) guideOrder(q *request) (any, error) {
	if q.r.Method == "GET" {
		return guideGroups(q, s.DB)
	}
	var v struct {
		Action, Name, Target string
		Revision             int64
		Order                []string
	}
	if q.decode(&v) != nil {
		return nil, bad
	}
	v.Target = strings.TrimSpace(v.Target)
	e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(q, "LOCK TABLE guide_categories IN EXCLUSIVE MODE"); err != nil {
			return err
		}
		groups, err := guideGroups(q, tx)
		if err != nil {
			return err
		}
		found := false
		var ids, names []string
		for _, g := range groups {
			if g.Name != "" {
				names = append(names, g.Name)
			}
			if g.Name == v.Name {
				ids = g.IDs
				found = true
			}
		}
		switch v.Action {
		case "delete":
			var id string
			if err := tx.QueryRow(q, "SELECT id FROM articles WHERE kind='guide' AND id=$1 AND revision=$2 AND NOT ann_deleted FOR UPDATE", v.Name, v.Revision).Scan(&id); err != nil {
				if err == pgx.ErrNoRows {
					return conflict
				}
				return err
			}
			impact, err := guideImpact(q, tx, id)
			if err != nil {
				return err
			}
			if impact.Total > 0 {
				return conflict
			}
			if _, err = tx.Exec(q, "UPDATE articles SET ann_deleted=true,published=false,revision=revision+1,updated=$2 WHERE id=$1", id, time.Now().Unix()); err != nil {
				return err
			}
		case "categories", "documents":
			stmt := "UPDATE articles SET guide_position=$2 WHERE id=$1 AND kind='guide'"
			if v.Action == "categories" {
				ids = names
				stmt = "UPDATE guide_categories SET position=$2 WHERE name=$1"
			} else if !found {
				return conflict
			}
			if len(ids) != len(v.Order) || len(ids) == 0 {
				return conflict
			}
			allowed := map[string]bool{}
			for _, id := range ids {
				allowed[id] = true
			}
			for _, id := range v.Order {
				if !allowed[id] {
					return conflict
				}
				delete(allowed, id)

			}
			// Normalize every rank, including rows whose index stayed the same after a deletion.
			batch := &pgx.Batch{}
			for i, id := range v.Order {
				batch.Queue(stmt, id, i+1)
			}
			if err := tx.SendBatch(q, batch).Close(); err != nil {
				return err
			}
		case "rename", "remove":
			if !found || v.Name == "" || v.Name == v.Target {
				return conflict
			}
			if v.Action == "rename" {
				if v.Target == "" || v.Target == "未分类" || v.Target == "所有分类" || len(v.Target) > 96 || strings.IndexFunc(v.Target, unicode.IsControl) >= 0 {
					return bad
				}
				for _, name := range names {
					if name == v.Target {
						return conflict
					}
				}
				if _, err = tx.Exec(q, "UPDATE guide_categories SET name=$2 WHERE name=$1", v.Name, v.Target); err != nil {
					return err
				}
			} else {
				valid := len(ids) == 0 && v.Target == ""
				for _, name := range names {
					if name == v.Target {
						valid = true
					}
				}
				if !valid {
					return conflict
				}
				if _, err = tx.Exec(q, "DELETE FROM guide_categories WHERE name=$1", v.Name); err != nil {
					return err
				}
			}
			if len(ids) > 0 {
				_, err = tx.Exec(q, `WITH moved AS (UPDATE articles SET category=$2,revision=revision+1,updated=$3,
 guide_position=coalesce((SELECT max(b.guide_position) FROM articles b WHERE b.kind='guide' AND b.category=$2),0)+array_position($4::text[],id)
 WHERE kind='guide' AND NOT ann_deleted AND category=$1 RETURNING *)
 INSERT INTO article_edits(id,revision,data,actor) SELECT id,revision,jsonb_build_object('id',id,'kind',kind,'title',title,'body',body,'published',published,'revision',revision,'updated',updated,'locale',locale,'audience',audience,'starts',starts,'category',category),$5 FROM moved`, v.Name, v.Target, time.Now().Unix(), ids, q.staff.ID)
				if err != nil {
					return err
				}
			}
		default:
			return bad
		}
		_, err = tx.Exec(q, "UPDATE audit_events SET target=$2,reason=$3 WHERE id=$1", q.auditID, v.Name, "guide-"+v.Action)
		return err
	})
	return true, e
}
