package control

import (
	"bytes"
	"context"
	"crypto/hmac"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"

	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
)

// This compares the frozen opening state. It is not valid after users have
// started placing orders, consuming data or exchanging sessions.
type FCBoardReconciliation struct {
	Checks   int      `json:"checks"`
	Passed   bool     `json:"opening_verified"`
	Failures []string `json:"differences"`
	// This program is a rehearsal only. No input may authorize a live switch.
	ProductionAuthorized bool `json:"production_authorized"`
}

func (s *Server) ReconcileFCBoard(ctx context.Context, x *FCBoardSnapshot) (FCBoardReconciliation, error) {
	var report FCBoardReconciliation
	if (!s.FCBoard.enabled() && !s.FCBoard.dataOnly()) || !fcComplete(x) {
		return report, errors.New("complete rehearsal snapshot required")
	}
	stamp, e := s.FCBoard.snapshotStamp(x)
	if e != nil {
		return report, e
	}
	tx, e := s.DB.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if e != nil {
		return report, e
	}
	defer tx.Rollback(context.Background())
	report, e = s.checkFCBoard(ctx, tx, x, stamp)
	if e == nil && !report.Passed {
		e = ErrFCBoardConflict
	}
	return report, e
}

type fcReadback struct {
	FCBoardReconciliation
	context.Context
	src    string
	tx     pgx.Tx
	err    error
	plans  map[int64]string
	groups map[int64]string
}

func (r *fcReadback) check(name string, ok bool) {
	r.Checks++
	if !ok {
		r.Failures = append(r.Failures, name)
	}
}
func (r *fcReadback) zero(name, sql string, args ...any) {
	if r.err != nil {
		return
	}
	var n int64
	if e := r.tx.QueryRow(r.Context, sql, args...).Scan(&n); e != nil {
		r.err = fmt.Errorf("FCBoard check %s: %w", name, e)
		return
	}
	r.check(name, n == 0)
}

// Subtract in both directions, including multiplicity. This also catches two
// customers having amounts, owners or recipients swapped with totals unchanged.
// SQL fragments are private constants. No names or queries come from the file.
func (r *fcReadback) same(name string, want any, actual string) {
	if r.err != nil {
		return
	}
	rows, e := json.Marshal(want)
	if e != nil {
		r.err = e
		return
	}
	if string(rows) == "null" {
		rows = []byte("[]")
	}
	r.zero(name, `WITH expected(v) AS (SELECT value FROM jsonb_array_elements($2::jsonb)),
    observed(v) AS (`+actual+`),differences AS (
        (TABLE expected EXCEPT ALL TABLE observed) UNION ALL
        (TABLE observed EXCEPT ALL TABLE expected)
    ) SELECT count(*) FROM differences`, r.src, rows)
}

type fcList [][]any

func (v *fcList) add(items ...any) { *v = append(*v, items) }

func (s *Server) checkFCBoard(ctx context.Context, tx pgx.Tx, x *FCBoardSnapshot, stamp string) (FCBoardReconciliation, error) {
	r := fcReadback{Context: ctx, tx: tx, src: x.Source}
	r.Failures = []string{}
	totals := fcControlTotals(x)
	r.check("source_inventory", totals != nil && maps.Equal(totals, x.Handoff.Control))
	r.zero("source_snapshot", `SELECT count(*) FROM (SELECT 1 WHERE NOT EXISTS(SELECT FROM fcboard_import
        WHERE source=$1 AND fingerprint=$2 AND captured=$3)) z`, x.Source, stamp, x.Captured)
	if r.err != nil || len(r.Failures) != 0 {
		return r.FCBoardReconciliation, r.err
	}
	r.accounts(x, s.FCBoard)
	r.finance(x)
	r.coverage(x)
	r.traffic(x)
	r.community(x)
	r.Passed = r.err == nil && len(r.Failures) == 0
	return r.FCBoardReconciliation, r.err
}

// Check the actual stored login path in memory. A source reference or
// matching address does not prove that the member can still sign in.
// Never send a verifier to a SQL comparison, report, or failure message.
func (r *fcReadback) loginState(people map[int64]FCBoardUser, b *FCBoardBridge) {
	if r.err != nil {
		return
	}
	rows, err := r.tx.Query(r.Context, `SELECT u.legacy_id,a.id,a.rekey,a.secret FROM fcboard_users u
         JOIN accounts a ON a.id=u.account_id WHERE u.source=$1`, r.src)
	if err != nil {
		r.err = err
		return
	}
	defer rows.Close()
	seen, valid := 0, true
	for rows.Next() {
		var key int64
		var uid string
		var rekey bool
		var stored []byte
		if err := rows.Scan(&key, &uid, &rekey, &stored); err != nil {
			r.err = err
			return
		}
		u, known := people[key]
		if u.Deleted > 0 {
			u.Hash = ""
		}
		want, usable := b.password(u, uid)
		match := false
		if usable {
			match = hmac.Equal(stored, want)
		} else {
			// Recovery-only entries have a random, non-login marker.
			const prefix = "unavailable:"
			match = len(stored) == len(prefix)+48 && bytes.HasPrefix(stored, []byte(prefix))
		}
		clear(stored)
		clear(want)
		valid = valid && known && match && rekey == usable
		seen++
	}
	if err := rows.Err(); err != nil {
		r.err = err
		return
	}
	r.check("login_state", valid && seen == len(people))
}

func (r *fcReadback) accounts(x *FCBoardSnapshot, b *FCBoardBridge) {
	// Derive private references independently from the public numbers. The
	// source links, account rights and historical quotes must agree with them.
	r.plans, r.groups = map[int64]string{}, map[int64]string{}
	for table, keys := range map[string]map[int64]string{"plans": r.plans, "access_groups": r.groups} {
		rows, e := r.tx.Query(r, "SELECT number,id FROM "+table)
		if e != nil {
			r.err = e
			return
		}
		for rows.Next() {
			var n int64
			var key string
			if e = rows.Scan(&n, &key); e != nil {
				rows.Close()
				r.err = e
				return
			}
			keys[n] = key
		}
		if e = rows.Err(); e != nil {
			r.err = e
			return
		}
	}
	people := map[int64]FCBoardUser{}
	var operators, users, plans, groups, terms, bindings, sessions, devices fcList
	var avatars fcList
	for _, u := range x.Users {
		people[u.ID] = u
		if len(u.avatar) > 0 {
			avatars.add(u.ID, api.Hash(u.avatar))
		}
		if x.DataOnly && !u.Banned && u.Deleted == 0 && (u.Admin || u.Staff) {
			role := "support"
			if u.Admin {
				role = "manager"
			}
			operators.add(u.ID, role, u.Staff)
		}
		addr, uuid, sub := email(u.Email), u.UUID, u.SubscriptionHash
		if u.Deleted > 0 {
			addr, uuid, sub = "", "", ""
		}
		users.add(u.ID, addr, uuid, sub, u.Created, u.Deleted, u.Banned || u.Deleted > 0)
	}
	r.same("identities", users, `SELECT jsonb_build_array(u.legacy_id,
        CASE WHEN a.closed_at>0 AND a.email='deleted-'||a.id||'@migration.invalid' THEN '' ELSE a.email END,
        coalesce(u.legacy_uuid,''),coalesce(u.subscription_digest,''),a.registered_at,a.closed_at,a.suspended)
        FROM fcboard_users u JOIN accounts a ON a.id=u.account_id WHERE u.source=$1 AND a.closed_at=a.deleted_at AND a.member_no=u.legacy_id`)
	r.same("account_avatars", avatars, `SELECT jsonb_build_array(u.legacy_id,encode(sha256(a.avatar),'hex'))
        FROM fcboard_users u JOIN accounts a ON a.id=u.account_id WHERE u.source=$1 AND a.avatar IS NOT NULL`)
	r.loginState(people, b)
	if x.DataOnly {
		r.same("operator_roles", operators, `SELECT jsonb_build_array(u.legacy_id,s.role,s.employee) FROM fcboard_users u JOIN accounts a ON a.id=u.account_id JOIN staff s ON s.account_id=a.id WHERE u.source=$1 AND s.enabled AND s.email=a.email AND s.secret=a.secret AND NOT s.pending_review AND cardinality(s.extra_roles)=0`)
		r.zero("unmapped_manager", `SELECT count(*) FROM staff s WHERE s.enabled AND s.role='manager' AND NOT EXISTS(SELECT FROM fcboard_users u WHERE u.source=$1 AND u.account_id=s.account_id)`, r.src)
	} else {
		r.zero("operator_isolation", `SELECT count(*) FROM fcboard_users u JOIN accounts a ON a.id=u.account_id
        WHERE u.source=$1 AND EXISTS(SELECT FROM staff s WHERE s.account_id=a.id OR s.email=a.email)`, r.src)
	}
	for _, g := range x.Rights.Groups {
		groups.add(g.ID, r.groups[g.ID], strings.TrimSpace(g.Name))
	}
	r.same("permission_groups", groups, `SELECT jsonb_build_array(g.legacy_id,g.group_id,a.name) FROM fcboard_groups g
        JOIN access_groups a ON a.id=g.group_id WHERE g.source=$1`)
	plan := map[int64]FCBoardPlan{}
	for _, p := range x.Rights.Plans {
		plan[p.ID] = p
		key := r.plans[p.ID]
		listing := api.Product{Plan: key, NameEN: p.English, Description: p.Description, DescriptionEN: p.DescriptionEN, Prices: p.Prices}
		if x.DataOnly && len(p.Prices) > 0 {
			listing.Visible, listing.Renewable = p.Visible, p.Renewable
		}
		plans.add(p.ID, key, p, p.GiB<<30, max(p.Devices, 1), p.Speed, p.Group, strings.TrimSpace(p.Name), p.Rank, listing)
	}
	r.same("catalog", plans, `SELECT jsonb_build_array(p.legacy_id,p.plan_id,p.original,l.quota,l.device_limit,l.bandwidth_mbps,g.legacy_id,l.name,l.display_rank,d.config)
      FROM fcboard_plans p JOIN plans l ON l.id=p.plan_id JOIN products d USING(plan_id)
      JOIN access_plans ap USING(plan_id) JOIN fcboard_groups g ON g.group_id=ap.group_id AND g.source=p.source
      WHERE p.source=$1`)
	limits := map[int64]int{}
	for _, v := range x.Gateway.Users {
		if v.Override != nil {
			limits[v.User] = *v.Override
		} else {
			if !b.dataOnly() {
				limits[v.User] = v.Devices
			}
		}
	}
	for _, v := range x.Rights.Members {
		user := people[v.User]
		terms.add(v.User, v, v.Upload, v.Download, v.Upload+v.Download)
		if user.Deleted != 0 || v.Plan == 0 {
			continue
		}
		expires := int64(fcPermanent)
		if v.Expires != nil {
			expires = *v.Expires
		}
		devices := v.Devices
		if n, ok := limits[v.User]; ok {
			devices = n
		}
		method := x.Rights.DefaultReset
		if plan[v.Plan].Reset != nil {
			method = *plan[v.Plan].Reset
		}
		reset := fcNext(x.Captured, expires, method, v.Hold)
		var group string
		if v.Group != 0 {
			group = r.groups[v.Group]
		}
		bindings.add(v.User, r.plans[v.Plan], expires, reset, v.Quota, devices, v.Speed, method, v.Hold, group, v.Independent, v.Expires == nil)
	}
	r.same("opening_usage", terms, `SELECT jsonb_build_array(u.legacy_id,t.original,t.opening_upload,t.opening_download,a.used)
      FROM fcboard_users u JOIN fcboard_entitlements t USING(account_id) JOIN accounts a ON a.id=u.account_id WHERE u.source=$1`)
	r.same("effective_terms", bindings, `SELECT jsonb_build_array(u.legacy_id,a.plan_id,a.expires,a.reset_at,
      p.quota,p.device_limit,p.bandwidth_mbps,c.method,c.not_before,coalesce(i.group_id,g.group_id,''),i.account_id IS NOT NULL,t.permanent)
      FROM fcboard_users u JOIN accounts a ON a.id=u.account_id JOIN account_plans p USING(account_id)
      JOIN fcboard_entitlements t USING(account_id) JOIN subscription_calendars c USING(account_id)
      LEFT JOIN account_access i USING(account_id) LEFT JOIN account_plan_groups g ON g.account_id=a.id AND i.account_id IS NULL
      WHERE u.source=$1 AND a.reset_at=t.opening_next_reset`)
	r.zero("inactive_terms", `SELECT count(*) FROM fcboard_users u JOIN accounts a ON a.id=u.account_id
     JOIN fcboard_entitlements e USING(account_id) WHERE u.source=$1 AND (a.closed_at>0 OR (e.original->>'plan')::bigint=0)
     AND (a.expires<>0 OR a.reset_at<>0 OR a.plan_id<>'未开通')`, x.Source)
	now := time.Now().Unix()
	for _, v := range x.Sessions {
		u := people[v.User]
		if !v.Revoked && v.Expires > now && u.Deleted == 0 && !u.Banned {
			sessions.add(v.User, v.Digest, min(b.Until, v.Expires), false, v.Device, "")
		}
	}
	active := map[string]bool{}
	for _, d := range x.Gateway.Devices {
		active[d.ID] = d.Status == "active"
	}
	for _, v := range x.Gateway.Sessions {
		u := people[v.User]
		if v.Status == "active" && active[v.Device] && !u.Staff && !u.Admin && !u.Banned && v.Expires > max(x.Captured, now) {
			sessions.add(v.User, v.Digest, min(b.Until, v.Expires), true, v.Device, v.Sub)
		}
	}
	for _, d := range x.Gateway.Devices {
		devices.add(d.User, d.ID, d.Hash, d.Name, d.Platform, d.Seen)
	}
	r.same("device_ownership", devices, `SELECT jsonb_build_array(u.legacy_id,g.legacy_id,g.device_hash,d.name,d.platform,d.last_seen)
      FROM fcboard_users u JOIN fcboard_gateway_devices g USING(account_id)
      JOIN devices d ON d.id=g.device_id AND d.account_id=g.account_id WHERE u.source=$1`)
	r.same("valid_sessions", sessions, `SELECT jsonb_build_array(u.legacy_id,s.digest,s.expires,s.gateway,
      CASE WHEN s.gateway THEN g.legacy_id ELSE s.device_ref END,coalesce(s.gateway_sub,''))
      FROM fcboard_users u JOIN fcboard_sessions s USING(account_id)
      LEFT JOIN fcboard_gateway_devices g ON g.device_id=s.device_ref AND g.account_id=u.account_id
      WHERE u.source=$1 AND NOT s.revoked AND s.exchanged_at IS NULL`)
	r.zero("device_slots", `WITH a AS (
      SELECT s.account_id,s.device_ref id,s.expires,'fc-dg:'||s.digest digest FROM fcboard_sessions s JOIN fcboard_users u USING(account_id)
      WHERE u.source=$1 AND s.gateway AND NOT s.revoked
    ), b AS (
      SELECT d.account_id,d.id,s.expires,s.digest FROM devices d JOIN fcboard_users u USING(account_id) JOIN sessions s ON s.device_id=d.id
      WHERE u.source=$1 AND NOT d.revoked AND NOT s.revoked
    ) SELECT count(*) FROM ((TABLE a EXCEPT ALL TABLE b) UNION ALL (TABLE b EXCEPT ALL TABLE a)) diff`, x.Source)
}

func (r *fcReadback) finance(x *FCBoardSnapshot) {
	var wallets, orders, entries, shares, payouts fcList
	bonus := map[int64]int64{}
	var review FCBoardReport
	for _, o := range settlementOrders(x, &review) {
		bonus[o.Inviter] += o.Rebate
		payouts.add(o.Inviter, o.Number, o.Rebate, x.Captured)
		shares.add(-o.ID, o.Number, o.User, o.Inviter, o.Amount, o.Rebate, x.Captured)
	}
	if x.DataOnly {
		r.check("settlement_eligible", len(review.Issues) == 0)
		r.same("direct_commission", payouts, `SELECT jsonb_build_array(u.legacy_id,m.reference,m.delta,m.created) FROM money_ledger m JOIN fcboard_users u USING(account_id) WHERE u.source=$1 AND m.pocket='commission' AND m.event='history_direct_commission'`)
	}
	for _, w := range x.Finance.Wallets {
		wallets.add(w.User, w.Balance, w.Commission+bonus[w.User])
	}
	r.same("wallets", wallets, `SELECT jsonb_build_array(u.legacy_id,a.balance,a.commission)
        FROM fcboard_users u JOIN accounts a ON a.id=u.account_id WHERE u.source=$1`)
	// A correct closing amount alone is not enough. Verify both running
	// balances (including opening amounts) and every source ledger entry.
	r.zero("ledger", `WITH balances AS (
        SELECT m.*,sum(delta) OVER (PARTITION BY m.account_id,m.pocket ORDER BY seq) running
        FROM money_ledger m JOIN fcboard_users u USING(account_id) WHERE u.source=$1
    ), totals AS (
        SELECT account_id,sum(delta) FILTER(WHERE pocket='balance') bank,sum(delta) FILTER(WHERE pocket='commission') reward
        FROM balances GROUP BY account_id
    ) SELECT (SELECT count(*) FROM balances WHERE after_value<>running OR event NOT LIKE 'history_%')+
        (SELECT count(*) FROM fcboard_users u JOIN accounts a ON a.id=u.account_id LEFT JOIN totals w USING(account_id)
         WHERE u.source=$1 AND (a.balance<>coalesce(w.bank,0) OR a.commission<>coalesce(w.reward,0)))`, r.src)
	for _, v := range x.Finance.Entries {
		entries.add(v.User, v.Pocket, v.ID, v.Key, v)
	}
	if x.DataOnly {
		r.same("archived_postings", entries, `SELECT jsonb_build_array(legacy_user,pocket,legacy_id,source_key,original) FROM fcboard_ledger_archive WHERE source=$1`)
		r.zero("no_replayed_postings", `SELECT count(*) FROM money_ledger m JOIN fcboard_users u USING(account_id) WHERE u.source=$1 AND m.event <> 'history_opening' AND NOT (m.pocket='commission' AND m.event='history_direct_commission')`, r.src)
	} else {
		r.same("postings", entries, `SELECT jsonb_build_array(u.legacy_id,m.pocket,m.legacy_id,m.source_key,m.original)
        FROM fcboard_postings m JOIN fcboard_users u USING(account_id) WHERE u.source=$1 AND m.source=$1`)
	}
	ambiguous := ambiguousReferences(x)
	products := make(map[int64]FCBoardPlan, len(x.Rights.Plans))
	for _, p := range x.Rights.Plans {
		products[p.ID] = p
	}
	for _, o := range x.Finance.Orders {
		state := "paid"
		if o.Status == 2 {
			state = "cancelled"
		}
		// Reconstruct the receipt independently of the target order. A
		// preserved copy in fcboard_orders cannot validate a displayed quote.
		price := o.Amount + o.Balance
		q := api.Quote{Version: "fcboard-history", Action: "purchase", Kind: "legacy", Months: fcMonths[o.Period],
			Original: price + o.Discount + o.Credit - o.Returned, Final: price, Balance: o.Balance, Payable: o.Amount,
			Activity: o.Flash, Coupon: o.Coupon, Member: o.Discount - o.Flash - o.Coupon, Credit: o.Credit - o.Returned, Returned: o.Returned}
		if q.Months > 0 {
			q.Monthly = price / int64(q.Months)
		}
		if o.Period == "deposit" {
			q.Action, q.Kind = "deposit", "deposit"
		} else {
			product := products[o.Plan]
			q.Plan = r.plans[o.Plan]
			q.PlanName, q.PlanNameEN = product.Name, product.English
			if o.Period == "reset_price" {
				q.Action, q.Kind = "reset", "reset"
			}
		}
		reference := o.Reference
		if ambiguous[o.ID] {
			reference = ""
		}
		orders.add(o.ID, o.User, o.Number, o.Payment, reference, state, o.Status == 4, o.Created, o.Paid, o.Amount+o.Fee, q, o.Updated, o)
	}
	// Bound PostgreSQL JSONB parameter size and sort memory. Compare every
	// expected ID once, then check the full count to catch unexpected orders.
	r.zero("order_count", `SELECT abs(count(*)-$2::bigint) FROM fcboard_users u JOIN orders o USING(account_id) WHERE u.source=$1`, r.src, len(orders))
	for len(orders) > 0 && r.err == nil {
		n := min(4096, len(orders))
		batch := orders[:n]
		orders = orders[n:]
		r.same("orders", batch, `SELECT jsonb_build_array(p.legacy_id,u.legacy_id,o.order_no,p.payment_id,p.reference,o.status,p.credited,
        o.created,coalesce(o.paid,0),p.charged,o.quote,o.expires,p.original)
        FROM expected e JOIN fcboard_orders p ON p.source=$1 AND p.legacy_id=(e.v->>0)::bigint
        JOIN orders o ON p.order_id=o.id JOIN fcboard_users u ON u.account_id=o.account_id AND u.source=$1`)
	}
	var linked map[int64]bool
	if x.DataOnly {
		linked = linkedReceipts(x)
	}
	for _, v := range x.Community.Shares {
		if x.DataOnly && !linked[v.ID] {
			continue
		}
		shares.add(v.ID, v.Number, v.Buyer, v.User, v.Basis, v.Amount, v.Created)
	}
	r.same("settled_payees", shares, `SELECT jsonb_build_array(h.legacy_id,o.order_no,b.legacy_id,p.legacy_id,h.basis,h.net,h.settled)
        FROM imported_reward_history h JOIN orders o ON h.order_id=o.id
        JOIN fcboard_users b ON b.account_id=h.buyer AND b.source=h.source
        JOIN fcboard_users p ON p.account_id=h.payee AND p.source=h.source WHERE h.source=$1`)
	r.zero("order_numbers", `SELECT count(*) FROM fcboard_orders o LEFT JOIN order_numbers n USING(order_id)
 WHERE o.source=$1 AND o.legacy_id IS DISTINCT FROM n.number`, r.src)
	r.zero("no_new_rewards", `SELECT count(*) FROM referral_rewards b JOIN fcboard_orders o USING(order_id) WHERE o.source=$1`, r.src)
}

func (r *fcReadback) coverage(x *FCBoardSnapshot) {
	var old, rules, bindings fcList
	for _, n := range x.Nodes {
		old.add(n.ID, n.Enabled, n.Rate, n)
		for _, g := range n.Groups {
			rules.add(g, n.ID)
		}
	}
	r.same("legacy_nodes", old, `SELECT jsonb_build_array(legacy_id,enabled,rate,definition) FROM fcboard_nodes WHERE source=$1 AND import_source=source`)
	r.same("legacy_node_groups", rules, `SELECT jsonb_build_array(g.legacy_id,n.legacy_id)
        FROM fcboard_node_groups n JOIN fcboard_groups g USING(source,group_id) JOIN fcboard_nodes x ON x.source=n.source AND x.legacy_id=n.legacy_id WHERE n.source=$1 AND x.import_source=n.source`)
	r.same("group_decisions", x.Handoff.Groups, `SELECT reviewed FROM fcboard_line_decisions WHERE source=$1 AND legacy_id=(reviewed->>'group_id')::bigint`)
	for _, g := range x.Handoff.Groups {
		for _, l := range g.Lines {
			bindings.add(g.Group, l.ID, l.Rate)
		}
	}
	r.same("native_grants", bindings, `SELECT jsonb_build_array(g.legacy_id,l.id,l.rate_bp)
        FROM fcboard_groups g JOIN access_lines p USING(group_id) JOIN lines l ON l.id=p.line_id WHERE g.source=$1`)
	r.same("native_readiness", bindings, `SELECT jsonb_build_array(g.legacy_id,l.id,l.rate_bp)
        FROM fcboard_groups g JOIN access_lines p USING(group_id) JOIN available_lines v ON v.id=p.line_id
        JOIN lines l ON l.id=v.id JOIN agents a ON a.id=l.agent_id
        WHERE g.source=$1 AND a.enabled AND a.retired_at IS NULL AND l.enabled AND l.retired_at IS NULL
        AND NOT EXISTS(SELECT FROM route_jobs j WHERE j.line_id=l.id AND j.reason='archived')`)
	if r.err != nil {
		return
	}
	if x.Handoff.Direct {
		// Before provisioning, imported users must not receive unrelated default grants.
		r.zero("no_implicit_native_grants", `SELECT count(*) FROM authorized_account_lines a JOIN fcboard_users u USING(account_id) WHERE u.source=$1`, r.src)
		return
	}
	n, e := fcAccessDrift(r.Context, r.tx, x.Source)
	if e != nil {
		r.err = e
		return
	}
	r.check("effective_access", n == 0)
}

func (r *fcReadback) traffic(x *FCBoardSnapshot) {
	var days, barriers, batches fcList
	for _, d := range x.Traffic.History {
		u, v, ok := fcValidTraffic(d.Up, d.Down, d.Rate)
		if !ok {
			r.check("usage_overflow", false)
			return
		}
		days.add(d.User, time.Unix(d.At, 0).In(fcZone).Format("2006-01-02"), d.Rate, d.Up, d.Down, u+v, true)
	}
	for _, b := range x.Traffic.Barriers {
		barriers.add(b.Node, b.Cut)
		for _, v := range b.Applied {
			batches.add(b.Node, v.Batch, v.Fingerprint, b.Cut, true, false)
		}
	}
	r.same("usage_days", days, `SELECT jsonb_build_array(u.legacy_id,d.day,d.rate_bp,d.up,d.down,d.billed,d.snapshot)
        FROM imported_daily_usage d JOIN fcboard_users u USING(account_id) WHERE u.source=$1`)
	r.same("traffic_boundary", barriers, `SELECT jsonb_build_array(legacy_id,cut) FROM fcboard_barriers WHERE source=$1`)
	r.same("batch_receipts", batches, `SELECT jsonb_build_array(legacy_id,batch,fingerprint,received,opening,quarantined) FROM fcboard_batches WHERE source=$1`)
}

func (r *fcReadback) community(x *FCBoardSnapshot) {
	c := x.Community
	var records, terms, invites, cards, gifts, redemptions, coupons, articles, tickets, messages fcList
	for _, v := range c.Terms {
		records.add("terms", v.User, v.User, v)
		terms.add(v.User, v.Sponsor, v.Discount, v.Rate, v.All)
	}
	if x.DataOnly {
		var archived fcList
		for _, v := range c.Shares {
			archived.add("share", v.ID, v)
		}
		for _, v := range c.Rewards {
			archived.add("reward", v.ID, v)
		}
		r.same("referral_archive", archived, `SELECT jsonb_build_array(kind,legacy_id,original) FROM fcboard_referral_archive WHERE source=$1`)
	} else {
		for _, v := range c.Shares {
			records.add("share", v.ID, v.User, v)
		}
		for _, v := range c.Rewards {
			records.add("reward", v.ID, v.User, v)
		}
	}
	for _, v := range c.Coupons {
		records.add("coupon", v.ID, v.User, v)
		if (v.State == "available" || v.State == "pending") && v.Enabled && v.Until >= x.Captured {
			coupons.add(v.User, fcCatalogKey(x.Source, 'c', v.ID), v.Created)
		}
	}
	for _, v := range c.Redemptions {
		records.add("redemption", v.ID, v.User, v)
		redemptions.add(v.ID, v.User, v.At)
	}
	r.same("benefit_history", records, `SELECT jsonb_build_array(b.kind,b.legacy_id,u.legacy_id,b.original)
        FROM fcboard_benefits b JOIN fcboard_users u USING(source,account_id) WHERE u.source=$1`)
	r.same("referral_terms", terms, `SELECT jsonb_build_array(u.legacy_id,coalesce(p.legacy_id,0),a.member_bp,a.referral_bp,a.all_orders)
        FROM fcboard_users u JOIN accounts a ON a.id=u.account_id
        LEFT JOIN fcboard_users p ON p.account_id=a.inviter AND p.source=u.source WHERE u.source=$1 AND a.referral_override`)
	for _, v := range x.latestInvites() {
		invites.add(v.ID, v.User, v.Code, v)
	}
	r.same("invite_codes", invites, `SELECT jsonb_build_array(i.legacy_id,u.legacy_id,i.code,i.original)
        FROM fcboard_invites i JOIN fcboard_users u USING(source,account_id)
        JOIN accounts a ON a.id=u.account_id WHERE i.source=$1 AND i.active AND i.canonical=a.invite_code AND i.code=a.invite_code`)
	r.zero("no_stale_invites", `SELECT count(*) FROM fcboard_invites WHERE source=$1 AND (NOT active OR canonical<>code)`, r.src)
	for _, v := range c.Cards {
		carried := (v.Until == 0 || v.Until >= x.Captured) && (v.Remaining == nil || *v.Remaining > 0)
		cards.add(v.ID, v.Digest, carried, v)
		if carried {
			until := v.Until + 1
			if v.Until == 0 {
				until = fcPermanent
			}
			gifts.add(v.Digest, v.Value, until, v.Suffix)
		}
	}
	r.same("preserved_cards", cards, `SELECT jsonb_build_array(legacy_id,code_digest,carried,original) FROM fcboard_cards WHERE source=$1`)
	r.same("outstanding_cards", gifts, `SELECT jsonb_build_array(g.hash,g.amount,g.expires,g.suffix) FROM gifts g
        JOIN fcboard_cards c ON c.code_digest=g.hash WHERE c.source=$1 AND g.owner IS NULL AND g.created_by='fcboard'`)
	r.same("redemptions", redemptions, `SELECT jsonb_build_array(h.legacy_id,u.legacy_id,h.redeemed) FROM imported_gift_history h
        JOIN fcboard_users u ON u.account_id=h.owner AND u.source=h.source WHERE h.source=$1`)
	r.same("available_coupons", coupons, `SELECT jsonb_build_array(u.legacy_id,c.id,c.awarded_at) FROM coupons c
        JOIN fcboard_users u USING(account_id) WHERE u.source=$1 AND c.source='fcboard'`)
	for _, v := range c.Articles {
		articles.add(v.Kind, v.ID, v, v.Title, v.Body, v.TitleEN, v.BodyEN)
	}
	r.same("unpublished_content", articles, `SELECT jsonb_build_array(b.kind,b.legacy_id,b.original,a.title,a.body,a.ann_title_en,a.ann_body_en)
        FROM fcboard_articles b JOIN articles a ON a.id=b.article_id WHERE b.source=$1 AND NOT a.published AND a.kind=b.kind
          AND CASE WHEN a.kind='notice' THEN a.ann_no ELSE a.guide_no END=b.legacy_id`)
	for _, v := range c.Tickets {
		for _, m := range v.Messages {
			messages.add(v.ID, v.User, m.ID, m.Text, m.At, m.User != v.User, digest(m))
		}
		v.Messages = nil
		tickets.add(v.ID, v.User, v)
	}
	r.same("support_tickets", tickets, `SELECT jsonb_build_array(b.legacy_id,u.legacy_id,b.original) FROM fcboard_tickets b
        JOIN fcboard_users u USING(source,account_id) JOIN support_threads t ON t.id=b.thread_id AND t.account_id=u.account_id
        JOIN support_rounds s ON s.thread_id=t.id AND s.round_no=b.round_no WHERE b.source=$1`)
	r.same("support_messages", messages, `SELECT jsonb_build_array(b.legacy_id,u.legacy_id,
        CASE WHEN m.op_key~'^fcboard-[0-9]+$' THEN substr(m.op_key,9)::bigint END,m.body,m.created,m.from_staff,m.fingerprint)
        FROM fcboard_users u JOIN support_threads t USING(account_id) JOIN support_messages m ON m.thread_id=t.id
        LEFT JOIN fcboard_tickets b ON b.thread_id=t.id AND b.round_no=m.round_no AND b.account_id=u.account_id WHERE u.source=$1`)
	r.zero("silent_import", `SELECT count(*) FROM notification_events n JOIN fcboard_users u ON n.target=u.account_id WHERE u.source=$1`, r.src)
}
