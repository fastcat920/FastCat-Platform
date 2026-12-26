package control

import (
	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
)

// All visible groups participate in the optimistic lock. In particular a
// concurrent edit in the source group cannot turn a move into an overwrite.
func (s *Server) lineLayout(q *request) (any, error) {
	var in api.GroupLayout
	if q.decode(&in) != nil || len(in.Groups) == 0 || len(in.Groups) > 1000 {
		return nil, bad
	}
	ids := make([]string, 0, len(in.Groups))
	versions := map[string]int64{}
	for _, r := range in.Groups {
		if r.Version <= 0 || versions[r.ID] != 0 || r.Withdraw {
			return nil, bad
		}
		ids = append(ids, r.ID)
		versions[r.ID] = r.Version
	}
	switch in.Action {
	case "sort":
		if in.Target != "" || len(in.Lines) != 0 {
			return nil, bad
		}
	case "move", "primary":
		if len(in.Lines) == 0 || len(in.Lines) > 1000 || (in.Target != "" && versions[in.Target] == 0) || (in.Action == "primary" && in.Target == "") {
			return nil, bad
		}
	default:
		return nil, bad
	}
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if err := lockPlan(q, tx); err != nil {
			return err
		}
		rows, err := tx.Query(q, "SELECT id,version FROM line_groups ORDER BY id FOR UPDATE")
		if err != nil {
			return err
		}
		refs, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (api.GroupChange, error) {
			var v api.GroupChange
			e := row.Scan(&v.ID, &v.Version)
			return v, e
		})
		if err != nil {
			return err
		}
		if len(refs) != len(versions) {
			return conflict
		}
		for _, g := range refs {
			if versions[g.ID] != g.Version {
				return conflict
			}
		}
		if in.Action == "sort" {
			_, err = tx.Exec(q, `UPDATE line_groups SET position=u.pos,version=version+1
    FROM unnest($1::text[]) WITH ORDINALITY u(k,pos)
    WHERE id=u.k AND position<>u.pos`, ids)
			return err
		}
		return moveLineMembers(q, tx, in)
	})
	return api.Result{OK: err == nil}, err
}

func moveLineMembers(q *request, tx pgx.Tx, in api.GroupLayout) error {
	var ok bool
	if err := tx.QueryRow(q, `SELECT count(DISTINCT line_id)=cardinality($1::text[])
 FROM route_jobs WHERE state='active' AND line_id=ANY($1)`, in.Lines).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return conflict
	}
	// Moving replaces just the current main association. "primary" additionally
	// keeps that association. Unassigning explicitly clears all memberships.
	affected := map[string]bool{}
	touch := func(sql string, args ...any) error {
		rows, err := tx.Query(q, sql, args...)
		if err != nil {
			return err
		}
		changed, err := pgx.CollectRows(rows, pgx.RowTo[string])
		for _, id := range changed {
			affected[id] = true
		}
		return err
	}
	if in.Target == "" {
		if e := touch("DELETE FROM line_group_members WHERE line_id=ANY($1) RETURNING group_id", in.Lines); e != nil {
			return e
		}
	} else {
		if in.Action == "move" {
			if e := touch(`WITH current_main AS (
    SELECT DISTINCT ON (line_id) line_id,group_id FROM line_group_members m JOIN line_groups g ON m.group_id=g.id
    WHERE m.line_id=ANY($1) ORDER BY line_id,pinned DESC,g.position,g.id
   ) DELETE FROM line_group_members m USING current_main c
    WHERE (m.line_id,m.group_id)=(c.line_id,c.group_id) AND m.group_id<>$2 RETURNING m.group_id`, in.Lines, in.Target); e != nil {
				return e
			}
		}
		if e := touch(`UPDATE line_group_members SET pinned=false
    WHERE pinned AND group_id<>$2 AND line_id=ANY($1) RETURNING group_id`, in.Lines, in.Target); e != nil {
			return e
		}
		if e := touch(`INSERT INTO line_group_members(group_id,line_id,pinned)
   SELECT $1,unnest($2::text[]),true
   ON CONFLICT (group_id,line_id) DO UPDATE SET pinned=true WHERE NOT line_group_members.pinned RETURNING group_id`, in.Target, in.Lines); e != nil {
			return e
		}
		if e := tx.QueryRow(q, "SELECT count(*)<=1000 FROM line_group_members WHERE group_id=$1", in.Target).Scan(&ok); e != nil {
			return e
		}
		if !ok {
			return bad
		}
	}
	changed := make([]string, 0, len(affected))
	for id := range affected {
		changed = append(changed, id)
	}
	_, err := tx.Exec(q, "UPDATE line_groups SET version=version+1 WHERE id=ANY($1)", changed)
	return err
}
