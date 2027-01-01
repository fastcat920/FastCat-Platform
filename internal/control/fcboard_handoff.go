package control

import (
	"context"
	"maps"
	"math"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
)

// The handoff is supplied with a complete rehearsal, separately from the
// destination inventory. Partial projections are for individual stages only.
type FCBoardHandoff struct {
	Direct   bool               `json:"direct_groups,omitempty"`
	Source   string             `json:"source"`
	Captured int64              `json:"captured"`
	Control  map[string]int64   `json:"control"`
	Groups   []FCBoardLineGroup `json:"groups"`
}
type FCBoardLineGroup struct {
	Group    int64             `json:"group_id"`
	Old      []FCBoardOldRate  `json:"old_nodes"`
	Lines    []FCBoardLineRate `json:"lines"`
	Decision string            `json:"change_review"`
}
type FCBoardOldRate struct {
	ID   int64 `json:"node_id"`
	Rate int64 `json:"rate_bp"`
}
type FCBoardLineRate struct {
	ID   string `json:"line_id"`
	Rate int64  `json:"rate_bp"`
}

// Match the complete old set within the permission group, not a guessed line
// name, country or IP. Compare rate multisets so a 1x and a 3x target cannot be
// substituted for two 2x targets with an identical aggregate.
func fcBindingPolicy(x *FCBoardSnapshot, report *FCBoardReport) {
	groups := map[int64]map[int64]int64{}
	for _, g := range x.Rights.Groups {
		groups[g.ID] = map[int64]int64{}
	}
	roots := make(map[int64]FCBoardNode)
	for _, n := range x.Nodes {
		if n.Parent == 0 {
			roots[n.ID] = n
		}
	}
	for _, n := range x.Nodes {
		if n.Parent != 0 {
			root, ok := roots[n.Parent]
			if !ok || !root.Enabled {
				continue
			}
			n.Rate = root.Rate
		}
		if !n.Enabled || n.Hidden {
			continue
		}
		for _, g := range n.Groups {
			if groups[g] == nil {
				report.issue(n.ID, "unknown_node_group")
				return
			}
			groups[g][n.ID] = n.Rate
		}
	}
	seen := map[int64]bool{}
	for _, b := range x.Handoff.Groups {
		want, ok := groups[b.Group]
		if !ok || seen[b.Group] || b.Old == nil || len(b.Lines) == 0 || (b.Decision != "" && !fcName.MatchString(b.Decision)) {
			report.issue(b.Group, "invalid_or_empty_line_map")
			continue
		}
		seen[b.Group] = true
		actual := map[int64]int64{}
		var before, after []int64
		for _, n := range b.Old {
			if _, dup := actual[n.ID]; dup {
				report.issue(b.Group, "duplicate_source_node")
			}
			actual[n.ID] = n.Rate
			before = append(before, n.Rate)
		}
		if !maps.Equal(actual, want) {
			report.issue(b.Group, "legacy_access_or_rate_changed")
			continue
		}
		lines := map[string]bool{}
		for _, l := range b.Lines {
			if lines[l.ID] || !fcName.MatchString(l.ID) || l.Rate < 100 || l.Rate > 100000 {
				report.issue(b.Group, "invalid_or_duplicate_native_line")
			}
			lines[l.ID] = true
			after = append(after, l.Rate)
		}
		slices.Sort(before)
		slices.Sort(after)
		if !slices.Equal(before, after) {
			if b.Decision == "" {
				report.issue(b.Group, "access_or_rate_change_unreviewed")
			} else {
				report.ChangedGroups++
			}
		}
	}
	for _, g := range x.Rights.Groups {
		if !seen[g.ID] {
			report.issue(g.ID, "missing_native_group_map")
		}
	}
}

const fcAvailableLine = `SELECT EXISTS(
 SELECT FROM available_lines a JOIN lines l ON l.id=a.id JOIN agents ag ON ag.id=l.agent_id
 WHERE l.id=$1 AND l.rate_bp=$2 AND l.enabled AND l.retired_at IS NULL
 AND ag.enabled AND ag.retired_at IS NULL
 AND NOT EXISTS(SELECT FROM route_jobs j WHERE j.line_id=l.id AND j.reason='archived'))`

func (job *fcImport) importBindings() error {
	x := job.data
	if x.Handoff == nil {
		return nil
	}
	if !fcComplete(x) {
		job.report.issue(0, "incomplete_handoff")
		return nil
	}
	totals := fcControlTotals(x)
	if totals == nil || !maps.Equal(totals, x.Handoff.Control) {
		job.report.issue(0, "source_totals_mismatch")
		return nil
	}
	if x.Handoff.Direct {
		if len(x.Handoff.Groups) != 0 {
			job.report.issue(0, "unexpected_line_map")
			return nil
		}
		job.report.PendingFCP = len(x.Rights.Groups)
		return nil
	}
	fcBindingPolicy(x, job.report)
	if len(job.report.Issues) > 0 {
		return nil
	}
	for _, g := range x.Handoff.Groups {
		for _, l := range g.Lines {
			var ok bool
			if err := job.tx.QueryRow(job, fcAvailableLine, l.ID, l.Rate).Scan(&ok); err != nil {
				return err
			}
			if !ok {
				job.report.issue(g.Group, "native_line_unavailable_or_rate_changed")
				continue
			}
			if _, err := job.tx.Exec(job, "INSERT INTO access_lines(group_id,line_id) VALUES($1,$2)", job.groups[g.Group], l.ID); err != nil {
				return err
			}
			job.report.NativeBindings++
		}
		if _, err := job.tx.Exec(job, "INSERT INTO fcboard_line_decisions(source,legacy_id,reviewed) VALUES($1,$2,$3)", x.Source, g.Group, g); err != nil {
			return err
		}
	}
	if len(job.report.Issues) > 0 {
		return nil
	}
	n, e := fcAccessDrift(job, job.tx, x.Source)
	if e != nil {
		return e
	}
	if n > 0 {
		job.report.issue(0, "native_line_coverage_differs")
	}
	return nil
}

// Recheck actual access independently of the writes. An extra grant on the
// plan is as important as a missing grant, even for zero-traffic accounts.
func fcAccessDrift(ctx context.Context, tx pgx.Tx, src string) (int64, error) {
	var n int64
	err := tx.QueryRow(ctx, `WITH wanted AS (
 SELECT u.account_id,line->>'line_id' line_id
 FROM fcboard_users u JOIN fcboard_entitlements e USING(account_id)
 JOIN fcboard_line_decisions b ON b.source=u.source AND b.legacy_id=(e.original->>'group')::bigint
 CROSS JOIN LATERAL jsonb_array_elements(b.reviewed->'lines') line
 JOIN accounts a ON a.id=u.account_id
 WHERE u.source=$1 AND a.closed_at=0 AND (e.original->>'plan')::bigint>0
), actual AS (
 SELECT b.account_id,b.line_id FROM authorized_account_lines b JOIN fcboard_users u USING(account_id) WHERE u.source=$1
), mismatch AS ((TABLE wanted EXCEPT TABLE actual) UNION ALL (TABLE actual EXCEPT TABLE wanted))
 SELECT (SELECT count(*) FROM mismatch) + (SELECT count(*) FROM fcboard_users u JOIN accounts a ON a.id=u.account_id
 JOIN account_plans p ON p.account_id=a.id
 WHERE u.source=$1 AND a.closed_at=0 AND NOT a.suspended AND a.expires>extract(epoch FROM now())
 AND a.used<p.quota AND NOT EXISTS(SELECT FROM actual JOIN available_lines l ON l.id=actual.line_id WHERE actual.account_id=a.id))`, src).Scan(&n)
	return n, err
}

func fcComplete(x *FCBoardSnapshot) bool {
	return x != nil && x.Version == 1 && fcName.MatchString(x.Source) && x.Captured > 0 && len(x.Users) > 0 && x.Sessions != nil &&
		x.Rights != nil && len(x.Rights.Groups) > 0 && len(x.Rights.Members) == len(x.Users) && x.Finance != nil &&
		len(x.Finance.Wallets) == len(x.Users) && (len(x.Nodes) > 0 || (x.DataOnly && x.Handoff != nil && x.Handoff.Direct && strings.HasPrefix(x.Source, "fcboard-data-"))) && x.Traffic != nil && x.Gateway != nil && x.Community != nil &&
		x.Handoff != nil && x.Source == x.Handoff.Source && x.Captured == x.Handoff.Captured && x.Handoff.Control != nil
}

// Compare pre-transform counts and money/traffic totals obtained outside
// the importer. A missing table or extra key is never interpreted as a zero.
func fcControlTotals(x *FCBoardSnapshot) map[string]int64 {
	if !fcComplete(x) {
		return nil
	}
	r, f, g, c, t := x.Rights, x.Finance, x.Gateway, x.Community, x.Traffic
	out := map[string]int64{
		"users": int64(len(x.Users)), "deleted": 0, "suspended": 0, "sessions": int64(len(x.Sessions)),
		"groups": int64(len(r.Groups)), "plans": int64(len(r.Plans)), "quota_bytes": 0, "up_bytes": 0, "down_bytes": 0,
		"balance_cents": 0, "commission_cents": 0, "orders": int64(len(f.Orders)), "paid_orders": 0, "credited_orders": 0,
		"cancelled_orders": 0, "channel_cents": 0, "balance_entries": 0, "commission_entries": 0,
		"nodes": int64(len(x.Nodes)), "enabled_nodes": 0, "days": int64(len(t.History)), "daily_up": 0, "daily_down": 0,
		"barriers": int64(len(t.Barriers)), "receipts": 0, "gateway_users": int64(len(g.Users)),
		"devices": int64(len(g.Devices)), "device_sessions": int64(len(g.Sessions)),
		"terms": int64(len(c.Terms)), "codes": int64(len(c.Codes)), "shares": int64(len(c.Shares)),
		"settled_cents": 0, "rewards": int64(len(c.Rewards)), "coupons": int64(len(c.Coupons)),
		"cards": int64(len(c.Cards)), "redemptions": int64(len(c.Redemptions)), "articles": int64(len(c.Articles)),
		"tickets": int64(len(c.Tickets)), "messages": 0,
	}
	valid := true
	add := func(k string, v int64) {
		if v < 0 || out[k] > math.MaxInt64-v {
			valid = false
			return
		}
		out[k] += v
	}
	for _, v := range x.Users {
		if v.Banned || v.Deleted > 0 {
			out["suspended"]++
		}
		if v.Deleted > 0 {
			out["deleted"]++
		}
	}
	for _, v := range r.Members {
		add("quota_bytes", v.Quota)
		add("up_bytes", v.Upload)
		add("down_bytes", v.Download)
	}
	for _, v := range f.Wallets {
		add("balance_cents", v.Balance)
		add("commission_cents", v.Commission)
	}
	for _, o := range f.Orders {
		switch o.Status {
		case 2:
			out["cancelled_orders"]++
		case 3:
			out["paid_orders"]++
		case 4:
			out["credited_orders"]++
		default:
			return nil
		}
		if o.Status != 2 && o.Payment > 0 {
			add("channel_cents", o.Amount)
			add("channel_cents", o.Fee)
		}
	}
	for _, p := range f.Entries {
		if p.Pocket != "balance" && p.Pocket != "commission" {
			return nil
		}
		out[p.Pocket+"_entries"]++
	}
	for _, n := range x.Nodes {
		if n.Enabled && !n.Hidden {
			out["enabled_nodes"]++
		}
	}
	for _, d := range t.History {
		add("daily_up", d.Up)
		add("daily_down", d.Down)
	}
	for _, b := range t.Barriers {
		add("receipts", int64(len(b.Applied)))
	}
	for _, v := range c.Shares {
		add("settled_cents", v.Amount)
	}
	for _, v := range c.Tickets {
		add("messages", int64(len(v.Messages)))
	}
	if !valid {
		return nil
	}
	return out
}
