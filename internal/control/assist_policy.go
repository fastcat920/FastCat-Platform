package control

import (
	"context"
	"net/http"
	"time"

	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
)

type assistPolicy struct {
	Revision   int64 `json:"revision"`
	Enabled    bool  `json:"enabled"`
	AI         bool  `json:"ai"`
	Deep       bool  `json:"deep"`
	Repair     bool  `json:"repair"`
	LogDays    int64 `json:"log_days"`
	ReportDays int64 `json:"report_days"`
	AuditDays  int64 `json:"audit_days"`
}

func getAssistPolicy(ctx context.Context, tx pgx.Tx) (assistPolicy, error) {
	var p assistPolicy
	err := tx.QueryRow(ctx, `SELECT revision,enabled,ai,deep,repair,log_days,report_days,audit_days FROM assist_policy WHERE singleton FOR SHARE`).Scan(&p.Revision, &p.Enabled, &p.AI, &p.Deep, &p.Repair, &p.LogDays, &p.ReportDays, &p.AuditDays)
	return p, err
}
func (p assistPolicy) permits(actor, scope string) bool {
	return p.Enabled && (actor != "ai" || p.AI) && (scope != "deep" || p.Deep) && (scope != "repair" || p.Repair)
}
func (p assistPolicy) legacyPermitted(scope string) bool {
	return p.Enabled && (scope == "diagnose" || scope == "refresh" && p.Repair)
}

func (s *Server) assistCenter(q *request) (any, error) {
	if !q.staff.HasRole("manager") || q.staff.ID == "bootstrap" {
		return nil, forbidden
	}
	var out struct {
		Incidents []assistIncident  `json:"incidents,omitempty"`
		Policy    assistPolicy      `json:"policy"`
		Events    []api.AssistEvent `json:"events"`
	}
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if q.r.Method == http.MethodPost {
			var v assistPolicy
			if q.decode(&v) != nil || v.Revision <= 0 || v.LogDays < 1 || v.LogDays > 7 || v.ReportDays < v.LogDays || v.ReportDays > 30 || v.AuditDays < v.ReportDays || v.AuditDays > 180 {
				return bad
			}
			tag, err := tx.Exec(q, `UPDATE assist_policy SET revision=revision+1,enabled=$2,ai=$3,deep=$4,repair=$5,log_days=$6,report_days=$7,audit_days=$8,
    log_visible_from=greatest(log_visible_from,$9::bigint-least(log_days,$6)*86400),
    report_visible_from=greatest(report_visible_from,$9::bigint-least(report_days,$7)*86400),
    audit_visible_from=greatest(audit_visible_from,$9::bigint-least(audit_days,$8)*86400)
    WHERE singleton AND revision=$1`, v.Revision, v.Enabled, v.AI, v.Deep, v.Repair, v.LogDays, v.ReportDays, v.AuditDays, time.Now().Unix())
			if err != nil {
				return err
			}
			if tag.RowsAffected() != 1 {
				return conflict
			}
			// An older client can still explicitly revoke its five-minute grant.
			// Turning a capability off must also invalidate its pending legacy work.
			if !v.Enabled || !v.Repair {
				if _, err = tx.Exec(q, `DELETE FROM support_permissions WHERE NOT $1 OR scope='refresh'`, v.Enabled); err != nil {
					return err
				}
			}
			if _, err = tx.Exec(q, `UPDATE assist_grants SET state='cancelled',changed_by='system' WHERE state IN ('pending','later','granted') AND
   (NOT $1 OR (actor='ai' AND NOT $2) OR (scope='deep' AND NOT $3) OR (scope='repair' AND NOT $4))`, v.Enabled, v.AI, v.Deep, v.Repair); err != nil {
				return err
			}
		}
		p, err := getAssistPolicy(q, tx)
		if err != nil {
			return err
		}
		out.Policy = p
		rows, err := tx.Query(q, `SELECT left(g.id,8),e.happened,CASE WHEN e.actor IN ('device','system') THEN e.actor WHEN e.actor=g.principal THEN g.actor ELSE 'member' END,e.event,g.scope,g.operation
    FROM assist_events e JOIN assist_grants g ON g.id=e.request_id CROSS JOIN assist_policy p WHERE g.created>=greatest($1,p.audit_visible_from) AND e.happened>=greatest($1,p.audit_visible_from) ORDER BY e.seq DESC LIMIT 150`, time.Now().Unix()-p.AuditDays*86400)
		if err != nil {
			return err
		}
		events, err := pgx.CollectRows(rows, pgx.RowToStructByPos[api.AssistEvent])
		if err != nil {
			return err
		}
		v := api.AssistState{Events: events}
		v.Describe()
		out.Events = v.Events
		out.Incidents, err = assistIncidents(q, tx, time.Now().Unix())
		return err
	})
	return out, err
}
