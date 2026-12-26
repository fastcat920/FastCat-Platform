package control

import (
	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
)

type preparedMachine struct {
	api.MachineInput
	Prepared bool   `json:"prepared"`
	Pool     string `json:"pool"`
	Disabled bool   `json:"disabled"`
}

// Save an inactive enrollment without issuing a usable installation secret.
func (s *Server) prepareMachine(q *request) (any, error) {
	var v struct {
		preparedMachine
		Cloud         string       `json:"cloud"`
		CloudRevision int64        `json:"cloud_revision"`
		Previous      *api.Machine `json:"previous,omitempty"`
	}
	if q.decode(&v) != nil || v.ID != "" || (v.Cloud != "" && v.Previous != nil) {
		return nil, bad
	}
	v.ID = "h-" + id()[:12]
	if v.Previous != nil {
		v.ID = v.Previous.ID
	}
	v.Prepared = true
	if !normalizeMachine(&v.MachineInput) {
		return nil, bad
	}
	e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if err := lockPlan(q, tx); err != nil {
			return err
		}
		if old := v.Previous; old != nil {
			previous := preparedMachine{MachineInput: old.MachineInput, Prepared: true, Pool: old.InitialPool, Disabled: old.InitiallyDisabled}
			tag, err := tx.Exec(q, "DELETE FROM host_enrollments WHERE scope='host' AND id=$1 AND expires=$2 AND quick=$3", old.ID, old.PendingUntil, previous)
			if err != nil {
				return err
			}
			if tag.RowsAffected() != 1 {
				return conflict
			}
		}
		tag, err := tx.Exec(q, `INSERT INTO host_enrollments(id,scope,digest,expires,quick)
 SELECT $1,'host',$2,1,$3 WHERE NOT EXISTS(SELECT FROM machines WHERE address=$4 AND archived_at IS NULL)
 AND NOT EXISTS(SELECT FROM host_enrollments WHERE scope='host' AND quick->>'address'=$4 AND (expires>extract(epoch from now()) OR quick->>'prepared'='true'))
 AND NOT EXISTS(SELECT FROM node_drafts WHERE config->>'address'=$4)
 AND ($5='' OR EXISTS(SELECT FROM front_pools WHERE id=$5 AND jsonb_array_length(members)<CASE WHEN EXISTS(SELECT FROM used_server_pools WHERE pool_id=$5) THEN 8 ELSE 128 END))`, v.ID, api.Hash([]byte(id())), v.preparedMachine, v.Address, v.Pool)
		if err == nil && tag.RowsAffected() != 1 {
			return conflict
		}
		if err == nil && v.Cloud != "" {
			return changeCloudHost(q, tx, v.Cloud, v.ID, v.CloudRevision)
		}
		return err
	})
	return v, e
}
func (s *Server) discardMachine(q *request) (any, error) {
	var v struct {
		Expires int64 `json:"expires"`
	}
	if q.decode(&v) != nil {
		return nil, bad
	}
	tag, e := s.DB.Exec(q, `DELETE FROM host_enrollments WHERE id=$1 AND scope='host' AND quick->>'prepared'='true' AND expires=$2`, q.r.PathValue("id"), v.Expires)
	if e == nil && tag.RowsAffected() != 1 {
		return nil, conflict
	}
	return api.Result{OK: e == nil}, e
}
