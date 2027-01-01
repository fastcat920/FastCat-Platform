package control

import (
	"crypto/sha256"
	"fmt"
	"strings"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/pricing"
)

// Zero device slots is meaningful only for an imported, existing subscriber.
// For subsequent sales operators must select a native cap (1..200).
type FCBoardRights struct {
	Zone         string               `json:"zone"`
	DefaultReset int                  `json:"default_reset"`
	Groups       []FCBoardGroup       `json:"groups"`
	Plans        []FCBoardPlan        `json:"plans"`
	Members      []FCBoardEntitlement `json:"members"`
}
type FCBoardGroup struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}
type FCBoardPlan struct {
	ID            int64       `json:"id"`
	Group         int64       `json:"group"`
	Name          string      `json:"name"`
	English       string      `json:"english"`
	Description   string      `json:"description"`
	DescriptionEN string      `json:"description_en"`
	Rank          int         `json:"rank"`
	GiB           int64       `json:"gib"`
	Devices       int         `json:"devices"`
	Speed         int         `json:"speed"`
	Reset         *int        `json:"reset"`
	Prices        []api.Price `json:"prices"`
	OneTime       *int64      `json:"one_time"`
	Capacity      *int64      `json:"capacity"`
	Visible       bool        `json:"visible"`
	Renewable     bool        `json:"renewable"`
}
type FCBoardEntitlement struct {
	User     int64  `json:"user_id"`
	Plan     int64  `json:"plan"`
	Group    int64  `json:"group"`
	Quota    int64  `json:"quota"`
	Upload   int64  `json:"upload"`
	Download int64  `json:"download"`
	Devices  int    `json:"devices"`
	Speed    int    `json:"speed"`
	Expires  *int64 `json:"expires"`
	Hold     int64  `json:"hold"`
	// Independent personal terms require explicit confirmation in the export.
	// Ordinary differences are subscription snapshots, retired on plan change.
	Independent bool `json:"independent"`
}

func fcCatalogKey(source string, kind byte, n int64) string {
	h := sha256.Sum256([]byte(source))
	return fmt.Sprintf("fc%c-%x-%d", kind, h[:8], n)
}
func (job *fcImport) importCatalog() error {
	r := job.data.Rights
	if r == nil {
		return nil
	}
	if r.Zone != "Asia/Shanghai" || r.DefaultReset < 0 || r.DefaultReset > 4 || r.Plans == nil || r.Groups == nil || r.Members == nil {
		job.report.issue(0, "incomplete_catalog_or_timezone")
		return nil
	}
	src := job.data.Source
	for _, g := range r.Groups {
		name := strings.TrimSpace(g.Name)
		if g.ID <= 0 || name == "" || len(name) > 160 || job.groups[g.ID] != "" {
			job.report.issue(g.ID, "invalid_access_group")
			continue
		}
		key := fcCatalogKey(src, 'g', g.ID)
		tag, err := job.tx.Exec(job, "INSERT INTO access_groups(id,name) VALUES($1,$2) ON CONFLICT DO NOTHING", key, name)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			job.report.issue(g.ID, "access_group_collision")
			continue
		}
		if _, err = job.tx.Exec(job, "INSERT INTO fcboard_groups(source,legacy_id,group_id) VALUES($1,$2,$3)", src, g.ID, key); err != nil {
			return err
		}
		job.groups[g.ID] = key
		job.report.Groups++
	}
	for _, p := range r.Plans {
		name := strings.TrimSpace(p.Name)
		if p.ID <= 0 || job.plans[p.ID].ID != 0 || name == "" || len(name) > 160 || job.groups[p.Group] == "" ||
			p.GiB <= 0 || p.GiB > 8388607 || p.Devices < 0 || p.Devices > 200 || p.Speed < 0 || p.Speed > 100000 ||
			p.Rank < 0 || p.Rank > 2147483647 || p.Prices == nil || p.Reset != nil && (*p.Reset < 0 || *p.Reset > 4) {
			job.report.issue(p.ID, "invalid_plan_or_missing_group")
			continue
		}
		// The old global method 3 falls through to method 4 in ResetTraffic.
		// Require an audited explicit policy instead of silently granting both.
		if p.Reset == nil && r.DefaultReset == 3 {
			job.report.issue(p.ID, "ambiguous_global_annual_reset")
			continue
		}
		key := fcCatalogKey(src, 'p', p.ID)
		product := api.Product{Plan: key, Prices: p.Prices, NameEN: p.English, Description: p.Description, DescriptionEN: p.DescriptionEN}
		if !pricing.ProductTextValid(product) || len(p.Prices) > 0 && !pricing.ProductValid(product) {
			job.report.issue(p.ID, "unsupported_plan_price_or_text")
			continue
		}
		for _, price := range p.Prices {
			if price.Campaign != nil || price.Months == 0 {
				job.report.issue(p.ID, "non_subscription_price")
			}
		}
		if p.OneTime != nil || p.Capacity != nil || p.Devices == 0 || len(p.Prices) == 0 {
			job.report.ReviewPlans++
		}
		tag, err := job.tx.Exec(job, `INSERT INTO plans(id,name,quota,device_limit,bandwidth_mbps,display_rank)
            VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT DO NOTHING`, key, name, p.GiB<<30, max(p.Devices, 1), p.Speed, p.Rank)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			job.report.issue(p.ID, "plan_collision")
			continue
		}
		if _, err = job.tx.Exec(job, "INSERT INTO fcboard_plans(source,legacy_id,plan_id,original) VALUES($1,$2,$3,$4)", src, p.ID, key, p); err != nil {
			return err
		}
		if _, err = job.tx.Exec(job, "INSERT INTO access_plans(group_id,plan_id) VALUES($1,$2)", job.groups[p.Group], key); err != nil {
			return err
		}
		// No sales before coverage, payment, renewal and policy validation.
		if _, err = job.tx.Exec(job, "INSERT INTO products(plan_id,config) VALUES($1,$2)", key, product); err != nil {
			return err
		}
		job.plans[p.ID] = p
		job.report.Plans++
	}
	return nil
}

const fcMaxValue int64 = 1<<53 - 1

func (job *fcImport) importRights() error {
	r := job.data.Rights
	if r == nil {
		return nil
	}
	seen := map[int64]bool{}
	deleted := map[int64]bool{}
	for _, u := range job.data.Users {
		deleted[u.ID] = u.Deleted > 0
	}
	for _, v := range r.Members {
		uid := job.accounts[v.User]
		if uid == "" || seen[v.User] || v.Plan < 0 || v.Group < 0 || v.Upload < 0 || v.Download < 0 || v.Upload > fcMaxValue-v.Download ||
			v.Quota < 0 || v.Quota > fcMaxValue || v.Devices < 0 || v.Devices > 200 || v.Speed < 0 || v.Speed > 100000 ||
			v.Hold < 0 || v.Hold >= fcPermanent || v.Expires != nil && (*v.Expires < 0 || *v.Expires >= fcPermanent) {
			job.report.issue(v.User, "invalid_or_duplicate_entitlement")
			continue
		}
		seen[v.User] = true
		expiry := fcPermanent
		if v.Expires != nil {
			expiry = *v.Expires
		}
		var next int64
		isSubscriber := !deleted[v.User] && (v.Plan > 0 || v.Quota > 0 && expiry > job.data.Captured)
		if isSubscriber {
			p := job.plans[v.Plan]
			if v.Plan == 0 || p.ID == 0 || v.Group != 0 && job.groups[v.Group] == "" || v.Quota == 0 || v.Independent && v.Group == 0 {
				job.report.issue(v.User, "missing_plan_group_or_personal_terms")
				continue
			}
			method := r.DefaultReset
			if p.Reset != nil {
				method = *p.Reset
			}
			if method == 1 && v.Hold > job.data.Captured {
				job.report.issue(v.User, "conflicting_reset_hold")
				continue
			}
			next = fcNext(job.data.Captured, expiry, method, v.Hold)
			if expiry == fcPermanent {
				job.report.Permanent++
			}
			if v.Devices == 0 {
				job.report.Unlimited++
			}
			key := fcCatalogKey(job.data.Source, 'p', p.ID)
			// Change plan while expiry is still zero. This avoids sending a
			// purchase notice and lets the normal plan-change trigger run.
			if _, err := job.tx.Exec(job, "UPDATE accounts SET plan_id=$1 WHERE id=$2", key, uid); err != nil {
				return err
			}
			var groups []string
			if v.Group != p.Group {
				groups = []string{}
				if v.Group != 0 {
					groups = append(groups, job.groups[v.Group])
				}
			}
			if v.Independent {
				if _, err := job.tx.Exec(job, "INSERT INTO account_access(account_id,group_id) VALUES($1,$2)", uid, job.groups[v.Group]); err != nil {
					return err
				}
			}
			if _, err := job.tx.Exec(job, `UPDATE accounts SET expires=$2,reset_at=$3,
                held_groups=$4,held_quota=CASE WHEN NOT $8 THEN $5::bigint END,
                held_devices=CASE WHEN NOT $8 OR $6::int=0 THEN $6::smallint END,
                held_bandwidth=CASE WHEN NOT $8 THEN $7::int END,
                custom_quota=CASE WHEN $8 THEN $5 END,custom_devices=CASE WHEN $8 THEN nullif($6,0) END,
                custom_bandwidth=CASE WHEN $8 THEN $7 END WHERE id=$1`, uid, expiry, next, groups, v.Quota, v.Devices, v.Speed, v.Independent); err != nil {
				return err
			}
			if _, err := job.tx.Exec(job, "INSERT INTO subscription_calendars(account_id,method,not_before) VALUES($1,$2,$3)", uid, method, v.Hold); err != nil {
				return err
			}
		} else if !deleted[v.User] && expiry > job.data.Captured && v.Expires != nil {
			job.report.issue(v.User, "unmapped_active_account")
			continue
		}
		if _, err := job.tx.Exec(job, "UPDATE accounts SET used=$2 WHERE id=$1", uid, v.Upload+v.Download); err != nil {
			return err
		}
		if _, err := job.tx.Exec(job, `INSERT INTO fcboard_entitlements(account_id,original,opening_upload,opening_download,opening_next_reset,permanent)
          VALUES($1,$2,$3,$4,$5,$6)`, uid, v, v.Upload, v.Download, next, isSubscriber && v.Expires == nil); err != nil {
			return err
		}
		job.report.Rights++
	}
	for _, u := range job.data.Users {
		if !seen[u.ID] {
			job.report.issue(u.ID, "missing_member_rights")
		}
	}
	return nil
}
