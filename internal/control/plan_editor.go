package control

import (
	"context"
	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/pricing"
	"github.com/jackc/pgx/v5"
	"strings"
	"time"
)

// Include the membership snapshot in the edit version, even when changes
// came from another console or a previous version of the group editor.
const planMembership = `ARRAY(SELECT group_id FROM access_plans WHERE plan_id=l.id ORDER BY group_id)`
const planVersion = `jsonb_build_array(l.xmin::text,p.xmin::text,` + planMembership + ` )::text`

func (s *Server) savePlan(q *request) (any, error) {
	var v struct {
		Plan         api.Plan
		Product      api.Product
		Version      string
		SyncExisting bool `json:"sync_existing"`
		Groups       []string
	}
	if q.decode(&v) != nil || v.Groups == nil || len(v.Groups) > 1000 {
		return nil, bad
	}
	p, c := v.Plan, v.Product
	p.Name = strings.TrimSpace(p.Name)
	if (p.ID != "" || v.Version != "") && !shortName.MatchString(p.ID) || p.ID == "未开通" || p.Name == "" || len(p.Name) > 160 || p.Quota <= 0 || p.Devices < 1 || p.Devices > 200 || p.Bandwidth < 0 || p.Bandwidth > 100000 || c.Plan != p.ID || c.Prices == nil {
		return nil, bad
	}
	c.NameEN = strings.TrimSpace(c.NameEN)
	c.DescriptionEN = strings.TrimSpace(c.DescriptionEN)
	subscriptionPrices(&c)
	if len(c.Prices) == 0 {
		if c.Visible || c.Renewable || c.Level < 0 || c.Level > 9999 || !pricing.ProductTextValid(c) {
			return nil, bad
		}
	}
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if e := lockPlan(q, tx); e != nil {
			return e
		}
		wasCovered := false
		if v.Version == "" {
			e := tx.QueryRow(q, "INSERT INTO plans(id,name,device_limit,quota,bandwidth_mbps) VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING RETURNING id", p.ID, p.Name, p.Devices, p.Quota, p.Bandwidth).Scan(&p.ID)
			if e == pgx.ErrNoRows {
				return conflict
			}
			if e != nil {
				return e
			}
			c.Plan = p.ID
		} else {
			var version string
			e := tx.QueryRow(q, `SELECT `+planVersion+` FROM plans l LEFT JOIN products p ON p.plan_id=l.id WHERE l.id=$1 FOR UPDATE OF l`, p.ID).Scan(&version)
			if e == pgx.ErrNoRows {
				return conflict
			}
			if e != nil {
				return e
			}
			if version != v.Version {
				return conflict
			}
			if e = tx.QueryRow(q, `SELECT EXISTS(SELECT 1`+enabledBinding+`) FROM plans p WHERE p.id=$1`, p.ID).Scan(&wasCovered); e != nil {
				return e
			}
			// Capture the previous subscription before replacing either table. A
			// later opt-out edit must never overwrite an older held value.
			_, e = tx.Exec(q, `WITH previous AS (
 SELECT ARRAY(SELECT group_id FROM access_plans WHERE plan_id=$1 ORDER BY group_id) AS groups
), delta AS (
 SELECT p.*,groups,groups<>ARRAY(SELECT g FROM unnest($6::text[]) g ORDER BY g) AS groups_changed,
 (p.quota,p.device_limit,p.bandwidth_mbps) IS DISTINCT FROM ($3::bigint,$4::smallint,$5::integer) AS limits_changed
 FROM plans p CROSS JOIN previous WHERE p.id=$1
)
UPDATE accounts a SET
 held_quota=CASE WHEN $2 THEN NULL WHEN p.limits_changed THEN coalesce(a.held_quota,p.quota) ELSE a.held_quota END,
 held_devices=CASE WHEN a.held_devices=0 THEN 0 WHEN $2 THEN NULL WHEN p.limits_changed THEN coalesce(a.held_devices,p.device_limit) ELSE a.held_devices END,
 held_bandwidth=CASE WHEN $2 THEN NULL WHEN p.limits_changed THEN coalesce(a.held_bandwidth,p.bandwidth_mbps) ELSE a.held_bandwidth END,
 held_groups=CASE WHEN $2 THEN NULL WHEN p.groups_changed AND NOT EXISTS(SELECT FROM account_access u WHERE u.account_id=a.id)
 THEN coalesce(a.held_groups,p.groups) ELSE a.held_groups END,
 management_revision=management_revision+1
 FROM delta p WHERE a.plan_id=p.id AND a.closed_at=0 AND
 (p.limits_changed OR p.groups_changed OR ($2 AND (a.held_groups IS NOT NULL OR a.held_quota IS NOT NULL OR a.held_devices IS NOT NULL OR a.held_bandwidth IS NOT NULL)))`, p.ID, v.SyncExisting, p.Quota, p.Devices, p.Bandwidth, v.Groups)
			if e != nil {
				return e
			}
			if _, e = tx.Exec(q, "UPDATE plans SET name=$2,device_limit=$3,quota=$4,bandwidth_mbps=$5 WHERE id=$1", p.ID, p.Name, p.Devices, p.Quota, p.Bandwidth); e != nil {
				return e
			}
		}
		if len(c.Prices) > 0 && !pricing.ProductValid(c) {
			return bad
		}
		if e := replaceMembership(q, tx, false, p.ID, v.Groups); e != nil {
			return e
		}
		if _, e := tx.Exec(q, `INSERT INTO products(plan_id,config) VALUES($1,$2) ON CONFLICT(plan_id) DO UPDATE SET config=$2,updated_at=now()`, p.ID, c); e != nil {
			return e
		}
		// Listing an empty plan is valid. Still protect the last live binding
		// when editing an existing plan that already serves customers.
		if wasCovered {
			if e := checkUncovered(q, tx, `p.id=$1 AND `+protectedPlan+` AND NOT EXISTS(SELECT 1`+enabledBinding+`)`, p.ID); e != nil {
				return e
			}
		}
		_, e := tx.Exec(q, `UPDATE grants g SET expires=$2 FROM sessions s JOIN devices d ON d.id=s.device_id JOIN accounts a ON a.id=d.account_id
   WHERE g.session_digest=s.digest AND a.plan_id=$1 AND g.expires>$2 AND NOT EXISTS(SELECT FROM authorized_account_lines b WHERE b.account_id=a.id AND b.line_id=g.line_id)`, p.ID, time.Now().Unix())
		return e
	})
	return p, err
}

// Only the edited resource's links can change. A stale group editor must
// not be able to restore links removed here.
func replaceMembership(ctx context.Context, tx pgx.Tx, line bool, id string, groups []string) error {
	table, key := "access_plans", "plan_id"
	if line {
		table, key = "access_lines", "line_id"
	}
	var count int
	if e := tx.QueryRow(ctx, "SELECT count(*) FROM access_groups WHERE id=ANY($1::text[])", groups).Scan(&count); e != nil {
		return e
	}
	if count != len(groups) {
		return conflict
	}
	_, e := tx.Exec(ctx, `WITH removed AS (DELETE FROM `+table+` WHERE `+key+`=$1 AND NOT(group_id=ANY($2::text[])) RETURNING group_id),
 added AS (INSERT INTO `+table+`(group_id,`+key+`) SELECT unnest($2::text[]),$1 ON CONFLICT DO NOTHING RETURNING group_id)
 UPDATE access_groups SET revision=revision+1 WHERE id IN (SELECT group_id FROM removed UNION SELECT group_id FROM added)`, id, groups)
	return e
}

// Check the final set before removing any inherited authorization.
func checkLineGroups(ctx context.Context, tx pgx.Tx, line string, groups, plans []string) error {
	if groups == nil {
		return nil
	}
	if len(groups) > 1000 {
		return bad
	}
	if err := checkUncovered(ctx, tx, `EXISTS(SELECT FROM accounts a JOIN authorized_account_lines b ON b.account_id=a.id
 WHERE a.plan_id=p.id AND a.held_groups IS NOT NULL AND b.line_id=$1 AND NOT (a.held_groups && $2::text[])
 AND NOT (a.plan_id=ANY(coalesce($3::text[],'{}')))
 AND NOT EXISTS(SELECT FROM authorized_account_lines x JOIN lines l ON l.id=x.line_id WHERE x.account_id=a.id AND l.enabled AND l.retired_at IS NULL AND l.id<>$1))`, line, groups, plans); err != nil {
		return err
	}
	if err := checkUncovered(ctx, tx, `EXISTS(SELECT FROM account_access u JOIN accounts a ON a.id=u.account_id JOIN access_lines x ON x.group_id=u.group_id
 WHERE x.line_id=$1 AND a.plan_id=p.id AND NOT(u.group_id=ANY($2::text[])) AND NOT EXISTS(SELECT FROM access_lines y JOIN lines l ON l.id=y.line_id WHERE y.group_id=u.group_id AND l.id<>$1 AND l.enabled AND l.retired_at IS NULL))`, line, groups); err != nil {
		return err
	}
	return checkUncovered(ctx, tx, `p.id IN (SELECT plan_id FROM inherited_plan_lines WHERE line_id=$1)
 AND NOT EXISTS(SELECT FROM access_plans ap WHERE ap.plan_id=p.id AND ap.group_id=ANY($2::text[]))
 AND NOT (p.id=ANY(coalesce($3::text[],'{}'))) AND `+protectedPlan+` AND NOT EXISTS(SELECT 1`+enabledBinding+` AND l.id<>$1)`, line, groups, plans)
}

// Update only the selected flag. The catalog version also covers changes
// made by the price, permission and plan editors.
func (s *Server) planSwitch(q *request) (any, error) {
	var v struct {
		Plan, Version, Field string
		Enabled              *bool
	}
	if q.decode(&v) != nil || v.Enabled == nil || v.Version == "" || !shortName.MatchString(v.Plan) || (v.Field != "visible" && v.Field != "renewable") {
		return nil, bad
	}
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if e := lockPlan(q, tx); e != nil {
			return e
		}
		var version string
		var product api.Product
		e := tx.QueryRow(q, "SELECT "+planVersion+",p.config FROM plans l JOIN products p ON p.plan_id=l.id WHERE l.id=$1 FOR UPDATE OF l,p", v.Plan).Scan(&version, &product)
		if e == pgx.ErrNoRows {
			return conflict
		}
		if e != nil {
			return e
		}
		if version != v.Version {
			return conflict
		}
		subscriptionPrices(&product)
		if *v.Enabled {
			if !pricing.ProductValid(product) {
				return bad
			}
		}
		_, e = tx.Exec(q, "UPDATE products SET config=jsonb_set(config,ARRAY[$2::text],to_jsonb($3::boolean)), updated_at=now() WHERE plan_id=$1", v.Plan, v.Field, *v.Enabled)
		if e != nil {
			return e
		}
		key, before := "销售状态", product.Visible
		if v.Field == "renewable" {
			key, before = "允许续费", product.Renewable
		}
		return auditChanges(q, tx, v.Plan, key, switchChange(key, before, *v.Enabled))
	})
	return api.Result{OK: err == nil}, err
}
