package control

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/maintenance"
	"github.com/jackc/pgx/v5"
)

func (s *Server) taskRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /v1/admin/maintenance/batch/{batch}", s.wrap(s.taskList, "admin"))
	m.HandleFunc("GET /v1/admin/maintenance", s.wrap(s.taskList, "admin"))
	m.HandleFunc("POST /v1/admin/maintenance/preview", s.wrap(s.taskPreview, "admin"))
	m.HandleFunc("POST /v1/admin/maintenance/apply", s.wrap(s.taskApply, "admin"))
	m.HandleFunc("POST /v1/admin/maintenance/{id}/cancel", s.wrap(s.cancelMaintenance, "admin"))
}
func (s *Server) taskList(q *request) (any, error) {
	rows, e := s.DB.Query(q, `SELECT t.id,t.batch,b.action,t.state,t.reason,extract(epoch from t.created)::bigint,coalesce(extract(epoch from t.started)::bigint,0),coalesce(extract(epoch from t.finished)::bigint,0),t.target
 FROM maintenance_tasks t JOIN maintenance_batches b ON b.id=t.batch
 WHERE ($1::text <> '' AND t.batch::text=$1) OR ($1='' AND (t.state IN ('queued','running') OR t.seq IN(SELECT seq FROM maintenance_tasks ORDER BY seq DESC LIMIT 100)))
 ORDER BY t.created DESC,t.seq`, q.r.PathValue("batch"))
	if e != nil {
		return nil, e
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[api.MaintenanceRecord])
}
func (s *Server) cancelMaintenance(q *request) (any, error) {
	if q.decode(&struct{}{}) != nil {
		return nil, bad
	}
	tag, e := s.DB.Exec(q, `UPDATE maintenance_tasks SET state='cancelled',finished=now(),reason='operator' WHERE batch=$1 AND state='queued'`, q.r.PathValue("id"))
	if e == nil && tag.RowsAffected() == 0 {
		return nil, conflict
	}
	return api.Result{OK: e == nil}, e
}
func (s *Server) maintenancePlan(q *request, tx pgx.Tx, in api.MaintenanceInput) (api.MaintenancePlan, error) {
	plan := api.MaintenancePlan{Input: in}
	if !shortName.MatchString(in.Key) || len(in.Key) < 16 || len(in.Machines) == 0 || len(in.Machines) > 25 {
		return plan, bad
	}
	switch in.Action {
	case "enable", "disable", "check", "restart", "upgrade", "rollback", "archive":
	default:
		return plan, bad
	}
	// The operator's ordering is the rollout order. All planners use this
	// common lock before acquiring any host rows, including bulk route changes.
	if e := lockPlan(q, tx); e != nil {
		return plan, e
	}
	for i, id := range in.Machines {
		if !hostID.MatchString(id) || slices.Contains(in.Machines[:i], id) {
			return plan, bad
		}
		var info api.MachineInfo
		var online, enabled, blocked bool
		var t api.MaintenanceTarget
		e := tx.QueryRow(q, `SELECT h.id,h.name,h.address,h.version,h.info,h.enabled,coalesce(h.seen>=now()-interval '30 seconds',false),
  EXISTS(SELECT 1 FROM maintenance_tasks WHERE host_id=h.id AND state IN ('queued','running')) OR EXISTS(
   SELECT 1 FROM route_jobs j CROSS JOIN LATERAL jsonb_array_elements(
    (j.plan->'nodes') || coalesce(jsonb_path_query_array(j.plan,'$.alternates[*].nodes[*]'),'[]'::jsonb)
   ) n
   WHERE j.state='pending' AND n->>'machine'=h.id) OR EXISTS(SELECT 1 FROM route_slots ms JOIN route_jobs j ON ms.job=j.id WHERE ms.host_id=h.id AND ms.enabled AND j.state='pending'),
  ARRAY(SELECT DISTINCT l.name FROM route_slots ms JOIN route_jobs j ON j.id=ms.job JOIN lines l ON l.id=j.line_id WHERE j.state='active' AND ms.host_id=h.id AND ms.enabled ORDER BY l.name),
  ARRAY(SELECT agent_id FROM machine_services WHERE host_id=h.id AND enabled ORDER BY agent_id)
  FROM machines h WHERE id=$1 AND archived_at IS NULL FOR UPDATE`, id).Scan(&t.ID, &t.Name, &t.Address, &t.Version, &info, &enabled, &online, &blocked, &t.Lines, &t.Services)
		if e != nil {
			return plan, e
		}
		if blocked {
			return plan, api.Error{Code: "machine_busy"}
		}
		t.From = info.Build
		t.To = info.Build
		if in.Action == "archive" {
			if enabled {
				return plan, conflict
			}
			if e := checkMachineReferences(q, tx, id); e != nil {
				return plan, e
			}
		} else if in.Action == "enable" || in.Action == "disable" {
			if enabled == (in.Action == "enable") {
				return plan, conflict
			}
		} else {
			if !online || !enabled {
				return plan, api.Error{Code: "machine_offline"}
			}
			report := info.Receipt
			if report == nil || report.Current != info.Build || !maintenance.ValidReceipt(*report) || report.State == "running" {
				return plan, api.Error{Code: "worker_missing"}
			}
			if in.Action == "upgrade" {
				m, ok := s.AgentReleases[info.Arch]
				if !ok || m.OS != "linux" || m.Arch != info.Arch || m.Build <= report.Highest || info.OS != "linux" {
					return plan, api.Error{Code: "no_agent_update"}
				}
				t.To, t.SHA = maintenance.Tag(m), m.SHA
			}
			if in.Action == "rollback" {
				if report.Previous == "" || report.Previous == report.Current {
					return plan, api.Error{Code: "no_agent_rollback"}
				}
				t.To = report.Previous
			}
		}
		plan.Targets = append(plan.Targets, t)
	}
	b, e := json.Marshal(plan)
	if e != nil {
		return plan, e
	}
	plan.Digest = api.Hash(b)
	return plan, nil
}
func (s *Server) taskPreview(q *request) (any, error) {
	var in api.MaintenanceInput
	if q.decode(&in) != nil {
		return nil, bad
	}
	var p api.MaintenancePlan
	e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error { var e error; p, e = s.maintenancePlan(q, tx, in); return e })
	return p, e
}
func (s *Server) taskApply(q *request) (any, error) {
	var in api.MaintenanceApproval
	if q.decode(&in) != nil || !shortName.MatchString(in.Input.Key) || len(in.Digest) != 64 {
		return nil, bad
	}
	q.task = &taskContext{Reference: in.Input.Key}
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if e := lockPlan(q, tx); e != nil {
			return e
		}
		if err := lockOperationsSeat(q, tx); err != nil {
			return err
		}
		var same bool
		e := tx.QueryRow(q, "SELECT input=$2::jsonb AND digest=$3 FROM maintenance_batches WHERE id=$1", in.Input.Key, in.Input, in.Digest).Scan(&same)
		if e == nil {
			if !same {
				return conflict
			}
			return nil
		}
		if !errors.Is(e, pgx.ErrNoRows) {
			return e
		}
		p, e := s.maintenancePlan(q, tx, in.Input)
		if e != nil {
			return e
		}
		if in.Digest != p.Digest {
			return api.Error{Code: "replan"}
		}
		_, e = tx.Exec(q, "INSERT INTO maintenance_batches(id,action,actor,input,digest) VALUES($1,$2,$3,$4,$5)", in.Input.Key, in.Input.Action, q.staff.ID, in.Input, p.Digest)
		if e != nil {
			return e
		}
		for _, t := range p.Targets {
			state := "queued"
			if in.Input.Action == "archive" {
				if e = retireMachine(q, tx, t.ID); e != nil {
					return e
				}
				state = "succeeded"
			} else if in.Input.Action == "enable" || in.Input.Action == "disable" {
				enabled := in.Input.Action == "enable"
				if _, e = tx.Exec(q, "UPDATE machines SET enabled=$2,version=version+1 WHERE id=$1", t.ID, enabled); e != nil {
					return e
				}
				if !enabled {
					if e = disableMachine(q, tx, t.ID); e != nil {
						return e
					}
				}
				state = "succeeded"
			}
			if _, e = tx.Exec(q, `INSERT INTO maintenance_tasks(id,batch,host_id,target,state,finished)
   VALUES($1,$2,$3,$4,$5,CASE WHEN $5='succeeded' THEN now() END)`, id(), p.Input.Key, t.ID, t, state); e != nil {
				return e
			}
		}
		return nil
	})
	return api.Result{OK: err == nil}, err
}
func disableMachine(q *request, tx pgx.Tx, host string) error {
	if _, e := tx.Exec(q, `UPDATE agent_status SET healthy=false,reason='offline',seen=NULL WHERE agent_id IN(SELECT agent_id FROM machine_services WHERE host_id=$1)`, host); e != nil {
		return e
	}
	_, e := tx.Exec(q, `UPDATE grants SET expires=$2 WHERE expires>$2 AND NOT EXISTS(SELECT 1 FROM available_lines al WHERE al.id=grants.line_id) AND line_id IN (SELECT p.line_id FROM path_hops p JOIN machine_services m ON m.agent_id=p.agent_id WHERE m.host_id=$1)`, host, time.Now().Unix())
	return e
}
