package control

import (
	"errors"
	"net/http"
	"regexp"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/operations"
	"github.com/jackc/pgx/v5"
)

func (s *Server) cloudRoutes(m *http.ServeMux) {
	m.HandleFunc("POST /v1/hooks/aliyun/{id}", s.aliyunHook)
	m.HandleFunc(deskPattern, s.wrap(s.cloudDesk, "admin"))
	m.HandleFunc("GET /v1/admin/cloud/inventory", s.wrap(s.cloudDirectory, "admin"))
	m.HandleFunc("POST /v1/admin/cloud/accounts", s.wrap(s.saveCloudAccount, "admin"))
	m.HandleFunc("POST /v1/admin/cloud/expenses", s.wrap(s.saveHostExpense, "admin"))
	m.HandleFunc("GET /v1/admin/cloud/costs/{month}", s.wrap(s.costReport, "admin"))
	m.HandleFunc("POST /v1/admin/cloud/change/preview", s.wrap(s.inventoryChange, "admin"))
	m.HandleFunc("POST /v1/admin/cloud/change/apply", s.wrap(s.inventoryChange, "admin"))
	m.HandleFunc("POST /v1/admin/cloud/{id}/mirror", s.wrap(s.mirrorAction, "admin"))
	m.HandleFunc("POST /v1/admin/notices/{id}/retry", s.wrap(s.retryNotice, "admin"))
	m.HandleFunc("GET /v1/admin/cloud", s.wrap(s.cloudOverview, "admin"))
	m.HandleFunc("POST /v1/admin/cloud/preview", s.wrap(s.previewResource, "admin"))
	m.HandleFunc("POST /v1/admin/cloud/confirm", s.wrap(s.confirmResource, "admin"))
	m.HandleFunc("POST /v1/admin/cloud/link", s.wrap(s.linkResource, "admin"))
	m.HandleFunc("POST /v1/admin/cloud/{id}/reconcile", s.wrap(s.reconcileResource, "admin"))
	m.HandleFunc("POST /v1/admin/alerts/{id}/ack", s.wrap(s.ackAlert, "admin"))
}
func resourceAudit(q *request, tx pgx.Tx, j api.ResourceJob) error {
	if _, e := tx.Exec(q, "UPDATE audit_events SET target=$1 WHERE id=$2", j.ID, q.auditID); e != nil {
		return e
	}
	return operations.Event(q, tx, j)
}
func (s *Server) previewResource(q *request) (any, error) {
	var in api.ResourceRequest
	if q.decode(&in) != nil || !shortName.MatchString(in.Key) {
		return nil, bad
	}
	now := time.Now().Unix()
	spec, ok := s.Offers.Quote(in.Spec, s.Simulation, now)
	if !ok {
		return nil, bad
	}
	j := api.ResourceJob{ID: id(), Spec: spec, Deadline: now + 600, State: "preview", Updated: now, Revision: 1}
	j.Seal = operations.Seal(j, q.staff.ID)
	e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if err := lockOperationsSeat(q, tx); err != nil {
			return err
		}
		tag, e := tx.Exec(q, `INSERT INTO resource_jobs(id,owner,op_key,spec,deadline,seal,updated) VALUES($1,$2,$3,$4,$5,$6,$7)
   ON CONFLICT(owner,op_key) DO NOTHING`, j.ID, q.staff.ID, in.Key, j.Spec, j.Deadline, j.Seal, now)
		if e != nil {
			return e
		}
		if tag.RowsAffected() == 0 {
			j, e = operations.Job(tx.QueryRow(q, "SELECT "+operations.Fields+" FROM resource_jobs WHERE owner=$1 AND op_key=$2", q.staff.ID, in.Key))
			if e != nil {
				return e
			}
			if j.Spec != spec {
				return conflict
			}
			_, e = tx.Exec(q, "UPDATE audit_events SET target=$1 WHERE id=$2", j.ID, q.auditID)
			return e
		}
		return resourceAudit(q, tx, j)
	})
	return j, e
}

var resourceID = regexp.MustCompile("^[0-9a-f]{48}$")

func (s *Server) confirmResource(q *request) (any, error) {
	var in api.Confirmation
	if q.decode(&in) != nil || !resourceID.MatchString(in.ID) {
		return nil, bad
	}
	var j api.ResourceJob
	e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if err := lockOperationsSeat(q, tx); err != nil {
			return err
		}
		var e error
		j, e = operations.Job(tx.QueryRow(q, "SELECT "+operations.Fields+" FROM resource_jobs WHERE id=$1 AND owner=$2 FOR UPDATE", in.ID, q.staff.ID))
		if errors.Is(e, pgx.ErrNoRows) {
			return forbidden
		}
		if e != nil {
			return e
		}
		if j.Seal != in.Seal || j.Spec.Monthly != in.Monthly || operations.Seal(j, q.staff.ID) != j.Seal {
			return conflict
		}
		if j.State == "expired" {
			return conflict
		}
		if j.State != "preview" {
			_, e = tx.Exec(q, "UPDATE audit_events SET target=$1 WHERE id=$2", j.ID, q.auditID)
			return e
		}
		now := time.Now().Unix()
		if quote, ok := s.Offers.Quote(j.Spec, s.Simulation, now); !ok || quote != j.Spec || j.Deadline <= now {
			return conflict
		}
		state := "queued"
		if j.Spec.Provider == "manual" {
			state = "active"
		}
		j, e = operations.Job(tx.QueryRow(q, "UPDATE resource_jobs SET state=$2,external_id=$3,updated=$4,revision=revision+1 WHERE id=$1 RETURNING "+operations.Fields, j.ID, state, j.Spec.External, now))
		if e != nil {
			return e
		}
		return resourceAudit(q, tx, j)
	})
	return j, e
}
func (s *Server) linkResource(q *request) (any, error) {
	var in api.ResourceLink
	if q.decode(&in) != nil || !resourceID.MatchString(in.ID) || in.Revision <= 0 || in.Agent != "" && !shortName.MatchString(in.Agent) {
		return nil, bad
	}
	var j api.ResourceJob
	e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if e := lockPlan(q, tx); e != nil {
			return e
		}
		var e error
		j, e = operations.Job(tx.QueryRow(q, `UPDATE resource_jobs SET agent_id=nullif($2,''),updated=$4,revision=revision+1
    WHERE id=$1 AND revision=$3 AND state='active' AND spec->>'kind'='host'
    AND ($2='' OR NOT EXISTS(SELECT 1 FROM resource_jobs other WHERE other.agent_id=$2 AND other.state='active' AND other.id<>$1))
    AND ($2='' OR EXISTS(SELECT 1 FROM agents a WHERE a.id=$2 AND a.enabled AND NOT EXISTS(SELECT 1 FROM machine_services WHERE agent_id=a.id)))
    RETURNING `+operations.Fields, in.ID, in.Agent, in.Revision, time.Now().Unix()))
		if errors.Is(e, pgx.ErrNoRows) {
			return conflict
		}
		if e != nil {
			return e
		}
		j.Reason = "binding"
		return resourceAudit(q, tx, j)
	})
	return j, e
}
func (s *Server) reconcileResource(q *request) (any, error) {
	var j api.ResourceJob
	e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		var e error
		j, e = operations.Job(tx.QueryRow(q, `UPDATE resource_jobs SET state='checking',due=0,attempts=0,updated=$2,revision=revision+1
    WHERE id=$1 AND state='review' RETURNING `+operations.Fields, q.r.PathValue("id"), time.Now().Unix()))
		if errors.Is(e, pgx.ErrNoRows) {
			return conflict
		}
		if e != nil {
			return e
		}
		return resourceAudit(q, tx, j)
	})
	return j, e
}
func (s *Server) ackAlert(q *request) (any, error) {
	tag, e := s.DB.Exec(q, `UPDATE operation_alerts SET acknowledged=$2,staff_id=$3 WHERE id=$1 AND resolved=0
 AND ($4 OR kind='configuration') AND (acknowledged=0 OR staff_id=$3)`, q.r.PathValue("id"), time.Now().Unix(), q.staff.ID, q.staff.HasRole("ops"))
	if e != nil {
		return nil, e
	}
	if tag.RowsAffected() != 1 {
		return nil, conflict
	}
	return api.Result{OK: true}, nil
}
func (s *Server) cloudOverview(q *request) (any, error) {
	v := api.CloudOverview{Offers: s.Offers, Simulation: s.Simulation, Budget: s.MonthlyBudget}
	e := pgx.BeginTxFunc(q, s.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		totals := `SELECT coalesce(sum((spec->>'monthly')::bigint) FILTER(WHERE state='active'),0),
   coalesce(sum((spec->>'monthly')::bigint) FILTER(WHERE state IN ('queued','applying','checking','review')),0),
   (SELECT count(*) FROM notices WHERE state IN ('queued','sending')),(SELECT count(*) FROM notices WHERE state='failed') FROM resource_jobs`
		if err := tx.QueryRow(q, totals).Scan(&v.Monthly, &v.Pending, &v.Notices, &v.Failed); err != nil {
			return err
		}
		rows, e := tx.Query(q, "SELECT "+operations.Fields+" FROM resource_jobs WHERE state NOT IN ('preview','expired') ORDER BY updated DESC,id LIMIT 500")
		if e != nil {
			return e
		}
		v.Items, e = pgx.CollectRows(rows, func(row pgx.CollectableRow) (api.ResourceJob, error) { return operations.Job(row) })
		if e != nil {
			return e
		}
		rows, e = tx.Query(q, "SELECT id,kind,object,level,opened,acknowledged FROM operation_alerts WHERE resolved=0 ORDER BY acknowledged,opened DESC,id LIMIT 200")
		if e != nil {
			return e
		}
		v.Alerts, e = pgx.CollectRows(rows, pgx.RowToStructByPos[api.Alert])
		if e != nil {
			return e
		}
		rows, e = tx.Query(q, "SELECT job,state,at,reason FROM resource_events WHERE state NOT IN ('preview','expired') ORDER BY seq DESC LIMIT 100")
		if e != nil {
			return e
		}
		v.Events, e = pgx.CollectRows(rows, pgx.RowToStructByPos[api.ResourceEvent])
		if e != nil {
			return e
		}
		rows, e = tx.Query(q, "SELECT id,topic,ref,audience,created FROM notices WHERE state='failed' ORDER BY created,id LIMIT 100")
		if e != nil {
			return e
		}
		v.Backlog, e = pgx.CollectRows(rows, pgx.RowToStructByPos[api.Notice])
		return e
	})
	return v, e
}
func (s *Server) retryNotice(q *request) (any, error) {
	tag, e := s.DB.Exec(q, "UPDATE notices SET state='queued',attempts=0,retry_at=0,lease=NULL WHERE id=$1 AND state='failed'", q.r.PathValue("id"))
	if e != nil {
		return nil, e
	}
	if tag.RowsAffected() != 1 {
		return nil, conflict
	}
	return api.Result{OK: true}, nil
}
