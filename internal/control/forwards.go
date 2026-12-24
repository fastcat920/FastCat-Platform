package control

import (
	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
)

func (s *Server) forwards(q *request) (any, error) {
	rows, e := s.DB.Query(q, "SELECT config FROM server_forwards ORDER BY config->>'name',id")
	if e != nil {
		return nil, e
	}
	return pgx.CollectRows(rows, pgx.RowTo[api.ForwardRule])
}
func (s *Server) saveForward(q *request) (any, error) {
	var v api.ForwardRule
	if q.decode(&v) != nil {
		return nil, bad
	}
	remove := q.r.URL.Path == "/v1/admin/forwards/remove"
	if !remove {
		m := api.MachineInput{ID: "forward", Name: v.Name, Address: v.Address}
		if !normalizeMachine(&m) || len(v.Hosts) < 1 || len(v.Hosts) > 100 || v.Port < 1024 || v.Port > 65535 || v.Destination < 1 || v.Destination > 65535 || v.Protocol != "tcp" && v.Protocol != "udp" {
			return nil, bad
		}
		v.Name = m.Name
		v.Address = m.Address
	}
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if e := lockPlan(q, tx); e != nil {
			return e
		}
		if v.ID != "" {
			tag, e := tx.Exec(q, "DELETE FROM server_forwards WHERE id=$1 AND (config->>'version')::int=$2", v.ID, v.Version)
			if e != nil {
				return e
			}
			if tag.RowsAffected() != 1 {
				return conflict
			}
			if remove {
				return nil
			}
		} else if remove || v.Version != 0 {
			return bad
		} else {
			v.ID = "fw-" + id()[:16]
		}
		v.Version++
		var ok bool
		e := tx.QueryRow(q, `SELECT
 (SELECT count(*) FROM machines WHERE id=ANY($1) AND archived_at IS NULL AND NOT(address=$4 AND $3::int=$5::int))=cardinality($1::text[])
 AND NOT EXISTS(SELECT FROM machine_services WHERE host_id=ANY($1) AND transport=$2 AND port=$3)
 AND NOT EXISTS(SELECT FROM server_forwards WHERE config->'hosts' ?| $1 AND config->>'protocol'=$2 AND (config->>'port')::int=$3)`, v.Hosts, v.Protocol, v.Port, v.Address, v.Destination).Scan(&ok)
		if e != nil {
			return e
		}
		if !ok {
			return conflict
		}
		_, e = tx.Exec(q, "INSERT INTO server_forwards VALUES($1,$2)", v.ID, v)
		return e
	})
	return v, err
}
