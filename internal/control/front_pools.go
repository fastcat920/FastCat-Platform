package control

import (
	"net/http"
	"strings"

	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
)

func (s *Server) poolRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /v1/admin/front-pools", s.wrap(s.frontPools, "admin"))
	m.HandleFunc("POST /v1/admin/front-pools/save", s.wrap(s.saveFrontPool, "admin"))
	m.HandleFunc("POST /v1/admin/front-pools/{id}/remove", s.wrap(s.removeFrontPool, "admin"))
}

const poolSelect = `SELECT id,name,version,strategy,members FROM front_pools`

func (s *Server) frontPools(q *request) (any, error) {
	rows, e := s.DB.Query(q, poolSelect+" ORDER BY name,id")
	if e != nil {
		return nil, e
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[api.FrontPool])
}

func (s *Server) saveFrontPool(q *request) (any, error) {
	var p api.FrontPool
	if q.decode(&p) != nil {
		return nil, bad
	}
	p.Name = strings.TrimSpace(p.Name)
	if p.ID == "" && p.Version == 0 {
		p.ID = "pool-" + id()[:14]
	}
	if !hostID.MatchString(p.ID) || p.Name == "" || len(p.Name) > 160 || len(p.Members) < 1 || len(p.Members) > 8 || p.Version < 0 {
		return nil, bad
	}
	switch p.Strategy {
	case "weighted", "auto", "failover", "fixed":
	default:
		return nil, bad
	}
	var ids []string
	for _, m := range p.Members {
		if !hostID.MatchString(m.Machine) || m.Weight < 1 || m.Weight > 100 {
			return nil, bad
		}
		ids = append(ids, m.Machine)
	}
	query := `UPDATE front_pools SET name=$2,strategy=$3,members=$4,version=version+1 WHERE id=$1 AND version=$5 RETURNING version`
	if p.Version == 0 {
		query = `INSERT INTO front_pools(id,name,strategy,members,version) VALUES($1,$2,$3,$4,$5::bigint+1) RETURNING version`
	}
	e := s.saveTemplate(q, ids, query, &p.Version, p.ID, p.Name, p.Strategy, p.Members, p.Version)
	if e == pgx.ErrNoRows {
		return nil, conflict
	}
	return p, e
}

func (s *Server) removeFrontPool(q *request) (any, error) {
	return s.removeTemplate(q, `DELETE FROM front_pools WHERE id=$1 AND version=$2 AND NOT EXISTS(SELECT 1 FROM route_jobs WHERE state IN ('pending','active') AND plan->'input'->>'pool'=$1)`)
}
func (s *Server) removeTemplate(q *request, query string) (any, error) {
	var in api.TemplateDelete
	if q.decode(&in) != nil || in.Version < 1 {
		return nil, bad
	}
	e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if e := lockPlan(q, tx); e != nil {
			return e
		}
		tag, e := tx.Exec(q, query, q.r.PathValue("id"), in.Version)
		if e == nil && tag.RowsAffected() != 1 {
			return conflict
		}
		return e
	})
	return api.Result{OK: e == nil}, e
}

// Validate the referenced machines in the same transaction as the write.
// An archived host cannot reappear through a concurrent template edit.
func (s *Server) saveTemplate(q *request, ids []string, query string, version *int64, args ...any) error {
	return pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if e := lockPlan(q, tx); e != nil {
			return e
		}
		var count int
		if e := tx.QueryRow(q, "SELECT count(*) FROM machines WHERE id=ANY($1) AND archived_at IS NULL", ids).Scan(&count); e != nil {
			return e
		}
		if count != len(ids) {
			return bad
		}
		return tx.QueryRow(q, query, args...).Scan(version)
	})
}
