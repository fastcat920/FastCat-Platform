package control

import (
	"net/http"
	"strings"

	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
)

func (s *Server) poolRoutes(m *http.ServeMux) {
	s.lineGroupRoutes(m)
	m.HandleFunc("GET /v1/admin/front-pools/sync", s.wrap(s.poolSyncStatus, "admin"))
	m.HandleFunc("POST /v1/admin/front-pools/{id}/sync", s.wrap(s.retryPoolSync, "admin"))
	m.HandleFunc("GET /v1/admin/front-pools", s.wrap(s.frontPools, "admin"))
	m.HandleFunc("POST /v1/admin/front-pools/sort", s.wrap(s.sortRecords, "admin"))
	m.HandleFunc("POST /v1/admin/front-pools/save", s.wrap(s.saveFrontPool, "admin"))
	m.HandleFunc("POST /v1/admin/front-pools/{id}/remove", s.wrap(s.removeFrontPool, "admin"))
}

const poolSelect = `SELECT id,name,version,strategy,members FROM front_pools`

func readServerPool(q *request, tx pgx.Tx, id string) (api.FrontPool, error) {
	var pool api.FrontPool
	if !hostID.MatchString(id) {
		return pool, bad
	}
	err := tx.QueryRow(q, poolSelect+" WHERE id=$1 FOR SHARE", id).Scan(&pool.ID, &pool.Name, &pool.Version, &pool.Strategy, &pool.Members)
	if err == pgx.ErrNoRows {
		err = conflict
	}
	return pool, err
}

func (s *Server) frontPools(q *request) (any, error) {
	rows, e := s.DB.Query(q, poolSelect+" ORDER BY display_rank,name,id")
	if e != nil {
		return nil, e
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[api.FrontPool])
}

func (s *Server) saveFrontPool(q *request) (any, error) {
	var in struct {
		api.FrontPool
		Sync *bool `json:"sync_routes,omitempty"`
	}
	if q.decode(&in) != nil {
		return nil, bad
	}
	p := in.FrontPool
	p.Name = strings.TrimSpace(p.Name)
	if p.ID == "" && p.Version == 0 {
		p.ID = "pool-" + id()[:14]
	}
	if !hostID.MatchString(p.ID) || p.Name == "" || len(p.Name) > 160 || len(p.Members) > 128 || p.Version < 0 {
		return nil, bad
	}
	switch p.Strategy {
	case "weighted", "auto", "failover", "fixed", "least":
	default:
		return nil, bad
	}
	if p.Members == nil {
		p.Members = []api.FrontMember{}
	}
	var ids []string
	for _, m := range p.Members {
		if !hostID.MatchString(m.Machine) || m.Weight < 1 || m.Weight > 100 {
			return nil, bad
		}
		ids = append(ids, m.Machine)
	}
	// Compare JSON arrays in order. Renaming a pool never starts a rollout.
	query := `UPDATE front_pools SET name=$2,strategy=$3,members=$4,version=version+1,
 sync_version=CASE WHEN strategy<>$3 OR members<>$4 THEN CASE WHEN $6 THEN version+1 ELSE 0 END ELSE sync_version END,
 sync_actor=CASE WHEN strategy<>$3 OR members<>$4 THEN $7 ELSE sync_actor END
 WHERE id=$1 AND version=$5 AND (
 (jsonb_array_length($4::jsonb) BETWEEN 1 AND 8)
 OR NOT EXISTS (SELECT 1 FROM used_server_pools WHERE pool_id=$1)
 ) RETURNING version`
	args := []any{p.ID, p.Name, p.Strategy, p.Members, p.Version}
	if p.Version > 0 {
		args = append(args, in.Sync == nil || *in.Sync, q.staff.ID)
	}
	if p.Version == 0 {
		query = `INSERT INTO front_pools(id,name,strategy,members,version) VALUES($1,$2,$3,$4,$5::bigint+1) RETURNING version`
	}
	e := s.saveTemplate(q, ids, nil, query, &p.Version, args...)
	if e == pgx.ErrNoRows {
		return nil, conflict
	}
	return p, e
}

func (s *Server) removeFrontPool(q *request) (any, error) {
	return s.removeTemplate(q, `DELETE FROM front_pools WHERE id=$1 AND version=$2 AND NOT EXISTS(SELECT FROM host_enrollments WHERE scope='host' AND quick->>'pool'=$1) AND NOT EXISTS(SELECT 1 FROM used_server_pools WHERE pool_id=$1)`)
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
func (s *Server) saveTemplate(q *request, ids, groups []string, query string, version *int64, args ...any) error {
	return s.saveCheckedTemplate(q, nil, ids, groups, query, version, args...)
}
func (s *Server) saveCheckedTemplate(q *request, validate func(pgx.Tx) error, ids, groups []string, query string, version *int64, args ...any) error {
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
		if len(groups) > 0 {
			if e := tx.QueryRow(q, "SELECT count(*) FROM front_pools WHERE id=ANY($1) AND jsonb_array_length(members) BETWEEN 1 AND 8", groups).Scan(&count); e != nil {
				return e
			}
			if count != len(groups) {
				return api.Error{Code: "group_size"}
			}
		}
		if e := tx.QueryRow(q, query, args...).Scan(version); e != nil {
			return e
		}
		if validate != nil {
			return validate(tx)
		}
		return nil
	})
}
