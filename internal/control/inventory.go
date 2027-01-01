package control

import (
	"context"
	"encoding/json"
	"errors"
	"log"

	"regexp"
	"strings"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/operations"
	"github.com/jackc/pgx/v5"
)

var accountAlias = regexp.MustCompile("^[a-z0-9][a-z0-9_-]{0,62}$")
var metadataLabel = regexp.MustCompile(`^[\pL\pN .()（）_-]{1,48}$`)

func (s *Server) cloudDirectory(q *request) (any, error) {
	var out api.Inventory
	e := pgx.BeginTxFunc(q, s.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		rows, e := tx.Query(q, "SELECT alias,vendor,label,version,updated FROM cloud_directory ORDER BY alias")
		if e != nil {
			return e
		}
		out.Accounts, e = pgx.CollectRows(rows, pgx.RowToStructByPos[api.CloudAccount])
		if e != nil {
			return e
		}
		rows, e = tx.Query(q, "SELECT machine,version,currency,monthly,expires,updated FROM machine_expenses ORDER BY machine")
		if e != nil {
			return e
		}
		out.Expenses, e = pgx.CollectRows(rows, pgx.RowToStructByPos[api.HostExpense])
		if e != nil {
			return e
		}
		return s.mirrorStatus(q, tx, &out)
	})
	return out, e
}
func (s *Server) saveCloudAccount(q *request) (any, error) {
	var v api.CloudAccount
	if q.decode(&v) != nil || !accountAlias.MatchString(v.Alias) || v.Version < 0 {
		return nil, bad
	}
	v.Vendor = strings.TrimSpace(v.Vendor)
	v.Label = strings.TrimSpace(v.Label)
	if !metadataLabel.MatchString(v.Vendor) || !metadataLabel.MatchString(v.Label) {
		return nil, bad
	}
	v.Updated = time.Now().Unix()
	e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		var e error
		if v.Version == 0 {
			e = tx.QueryRow(q, `INSERT INTO cloud_directory(alias,vendor,label,version,updated) VALUES($1,$2,$3,1,$4) ON CONFLICT DO NOTHING RETURNING version`, v.Alias, v.Vendor, v.Label, v.Updated).Scan(&v.Version)
		} else {
			e = tx.QueryRow(q, `UPDATE cloud_directory SET vendor=$2,label=$3,updated=$4,version=version+1 WHERE alias=$1 AND version=$5 RETURNING version`, v.Alias, v.Vendor, v.Label, v.Updated, v.Version).Scan(&v.Version)
		}
		if errors.Is(e, pgx.ErrNoRows) {
			return conflict
		}
		if e != nil {
			return e
		}
		_, e = tx.Exec(q, "UPDATE audit_events SET target=$1 WHERE id=$2", v.Alias, q.auditID)
		return e
	})
	return v, e
}
func (s *Server) saveHostExpense(q *request) (any, error) {
	var v api.HostExpense
	if q.decode(&v) != nil || !hostID.MatchString(v.Machine) || v.Version < 0 || v.Expires < 0 || v.Expires > 253402300799 || v.Monthly != nil && (*v.Monthly < 0 || *v.Monthly > 1000000000) {
		return nil, bad
	}
	switch v.Currency {
	case "CNY", "USD", "EUR", "HKD", "JPY", "SGD", "GBP":
	default:
		return nil, bad
	}
	v.Updated = time.Now().Unix()
	e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if e := lockPlan(q, tx); e != nil {
			return e
		}
		var version int64
		e := tx.QueryRow(q, `SELECT coalesce((SELECT version FROM machine_expenses WHERE machine=$1),0) FROM machines
    WHERE id=$1 AND archived_at IS NULL AND NOT EXISTS(SELECT 1 FROM resource_jobs WHERE agent_id=$1 AND state='active') FOR UPDATE`, v.Machine).Scan(&version)
		if errors.Is(e, pgx.ErrNoRows) {
			return conflict
		}
		if e != nil {
			return e
		}
		if version != v.Version {
			return conflict
		}
		v.Version++
		_, e = tx.Exec(q, `INSERT INTO machine_expenses(machine,version,currency,monthly,expires,updated) VALUES($1,$2,$3,$4,$5,$6)
    ON CONFLICT(machine) DO UPDATE SET version=excluded.version,currency=excluded.currency,monthly=excluded.monthly,expires=excluded.expires,updated=excluded.updated`,
			v.Machine, v.Version, v.Currency, v.Monthly, v.Expires, v.Updated)
		if e != nil {
			return e
		}
		_, e = tx.Exec(q, "UPDATE audit_events SET target=$1 WHERE id=$2", v.Machine, q.auditID)
		return e
	})
	return v, e
}

// Keep quantities in hundredths of their original currency. Linked hosts use
// the resource's quote, even if an earlier self-managed cost remains on file.
const costRows = `SELECT id,spec->>'name',spec->>'kind',spec->>'account',coalesce(agent_id,''),spec->>'region','CNY',
 (spec->>'monthly')::bigint,CASE spec->>'provider' WHEN 'manual' THEN 'manual' WHEN 'lab' THEN 'simulation' ELSE 'estimate' END,
 coalesce((spec->>'expires')::bigint,0) FROM resource_jobs WHERE state='active'
 UNION ALL SELECT h.id,h.name,'host','',h.id,h.region,coalesce(c.currency,'CNY'),c.monthly,'self',coalesce(c.expires,0)
 FROM machines h LEFT JOIN machine_expenses c ON c.machine=h.id WHERE h.archived_at IS NULL
 AND NOT EXISTS(SELECT FROM resource_jobs r WHERE r.agent_id=h.id AND state='active' AND r.spec->>'kind'='host')
 ORDER BY 3,2,1`

func (s *Server) currentExpenses(ctx context.Context, now time.Time) (api.CostPeriod, error) {
	out := api.CostPeriod{Period: now.UTC().Format("2006-01"), AsOf: now.Unix()}
	rows, e := s.DB.Query(ctx, costRows)
	if e != nil {
		return out, e
	}
	out.Items, e = pgx.CollectRows(rows, pgx.RowToStructByPos[api.CostItem])
	return out, e
}
func (s *Server) snapshotExpenses(ctx context.Context, now time.Time) error {
	out, e := s.currentExpenses(ctx, now)
	if e != nil {
		return e
	}
	_, e = s.DB.Exec(ctx, `INSERT INTO expense_periods(period,as_of,items) VALUES($1,$2,$3)
 ON CONFLICT(period) DO UPDATE SET as_of=excluded.as_of,items=excluded.items WHERE expense_periods.as_of<=excluded.as_of`, out.Period, out.AsOf, out.Items)
	return e
}
func (s *Server) costReport(q *request) (any, error) {
	month := q.r.PathValue("month")
	now := time.Now().UTC()
	if month == "current" || month == now.Format("2006-01") {
		return s.currentExpenses(q, now)
	}
	if _, e := time.Parse("2006-01", month); e != nil {
		return nil, bad
	}
	out := api.CostPeriod{Period: month, Items: []api.CostItem{}}
	e := s.DB.QueryRow(q, "SELECT as_of,items FROM expense_periods WHERE period=$1", month).Scan(&out.AsOf, &out.Items)
	if errors.Is(e, pgx.ErrNoRows) {
		return out, nil
	}
	return out, e
}
func (s *Server) RunInventory(ctx context.Context) {
	timer := time.NewTicker(15 * time.Minute)
	defer timer.Stop()
	for {
		if e := s.TrackJob(ctx, "云资源快照", 900, func() error { return s.snapshotExpenses(ctx, time.Now()) }); e != nil && ctx.Err() == nil {
			log.Printf("cost snapshot failed (%T)", e)
		}
		s.syncMirrors(ctx)
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
	}
}

// Update the manual inventory only. A provider-created object must never be
// changed in place or treated as reconciled by editing the local directory.
func (s *Server) inventoryChange(q *request) (any, error) {
	var in api.InventoryChange
	if q.decode(&in) != nil || !resourceID.MatchString(in.ID) || in.Revision < 1 {
		return nil, bad
	}
	apply := q.r.Pattern == "POST /v1/admin/cloud/change/apply"
	var out api.InventoryPreview
	e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if e := lockPlan(q, tx); e != nil {
			return e
		}
		j, e := operations.Job(tx.QueryRow(q, "SELECT "+operations.Fields+" FROM resource_jobs WHERE id=$1 AND revision=$2 AND state='active' AND spec->>'provider'='manual' FOR UPDATE", in.ID, in.Revision))
		if errors.Is(e, pgx.ErrNoRows) {
			return conflict
		}
		if e != nil {
			return e
		}
		switch j.Spec.Kind {
		case "dns", "gtm", "certificate", "domain":
		default:
			return bad
		}
		out.Current = j.Spec
		out.Proposed = j.Spec
		out.Proposed.Value = strings.TrimSpace(in.Value)
		out.Proposed.Expires = in.Expires
		if _, ok := operations.Quote(out.Proposed, false, time.Now().Unix()); !ok || out.Current == out.Proposed {
			return bad
		}
		var ref = j.Spec.Name
		if j.Spec.Kind == "certificate" {
			ref = j.Spec.Value
		}
		rows, e := tx.Query(q, `SELECT DISTINCT l.name FROM lines l WHERE retired_at IS NULL AND
   (split_part(l.address,':',1)=ANY($1) OR l.server_name=ANY($1) OR
    EXISTS (SELECT 1 FROM route_entries r WHERE r.line_id=l.id AND split_part(r.address,':',1)=ANY($1)))
    ORDER BY l.name`, []string{ref, out.Proposed.Value})
		if e != nil {
			return e
		}
		out.Affected, e = pgx.CollectRows(rows, pgx.RowTo[string])
		if e != nil {
			return e
		}
		raw, e := json.Marshal([]any{in.ID, in.Revision, out})
		if e != nil {
			return e
		}
		out.Token = api.Hash(raw)
		if !apply {
			return nil
		}
		if in.Token != out.Token {
			return conflict
		}
		now := time.Now().Unix()
		if _, e = tx.Exec(q, `INSERT INTO asset_changes(job,revision,actor,changed,previous,proposed) VALUES($1,$2,$3,$4,$5,$6)`, in.ID, j.Revision+1, q.staff.ID, now, j.Spec, out.Proposed); e != nil {
			return e
		}
		j, e = operations.Job(tx.QueryRow(q, "UPDATE resource_jobs SET spec=$2,revision=revision+1,updated=$3 WHERE id=$1 RETURNING "+operations.Fields, in.ID, out.Proposed, now))
		if e != nil {
			return e
		}
		j.Reason = "manual_update"
		return resourceAudit(q, tx, j)
	})
	return out, e
}
