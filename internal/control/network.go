package control

import (
	"cmp"
	"encoding/json"
	"errors"
	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
	"net/url"
	"slices"
	"time"
)

func (s *Server) networkData(q *request) (*api.Network, error) {
	// Read the current route health, entitlement and public name from the
	// same snapshot. Never add members to the network from a group alone.
	rows, e := s.DB.Query(q, `WITH public_members AS (
  SELECT g.id,g.published->>'name' AS name,(g.published->>'position')::int AS position,
   jsonb_array_elements_text(g.published->'lines') AS line_id
  FROM line_groups g WHERE g.published IS NOT NULL
 ), by_line AS (
  SELECT line_id,jsonb_agg(jsonb_build_object('id',id,'name',name,'position',position)) groups FROM public_members GROUP BY line_id
 )
 SELECT l.id,l.name,l.address,l.server_name,l.revision,COALESCE(pt.group_id,''),coalesce(m.groups,'[]'::jsonb),
 COALESCE((SELECT jsonb_agg(jsonb_build_object('address',e.address,'strategy',e.strategy,'weight',e.weight,'active',e.active,'domain',e.domain,'delivery',e.delivery) ORDER BY e.branch) FROM route_entries e WHERE e.line_id=l.id),'[]'::jsonb)
 FROM accounts a
 JOIN plans p ON a.plan_id=p.id JOIN authorized_account_lines pl ON pl.account_id=a.id
 JOIN available_lines l ON pl.line_id=l.id JOIN agents ag ON l.agent_id=ag.id LEFT JOIN line_paths pt ON pt.line_id=l.id LEFT JOIN by_line m ON m.line_id=l.id
 WHERE a.id=$1 AND NOT a.suspended AND a.expires>$2 AND a.used<(p.quota+a.bonus_bytes) AND ag.enabled AND l.enabled ORDER BY l.display_rank,l.name,l.id`, q.account, time.Now().Unix())
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	nw := api.Network{Checks: s.Diagnostics}
	if s.CA != nil {
		nw.Trust = s.CA.Root.Raw
	}
	nw.Lines = []api.Line{}
	groups := map[string]int{}
	positions := map[string]int{}
	add := func(id, name, line string, position int) {
		i, ok := groups[id]
		if !ok {
			i = len(nw.Groups)
			groups[id] = i
			positions[id] = position
			nw.Groups = append(nw.Groups, api.Group{ID: id, Name: name})
		}
		nw.Groups[i].Lines = append(nw.Groups[i].Lines, line)
	}
	var revisions []int64
	for rows.Next() {
		var l api.Line
		var group string
		var revision int64
		var entries []routeEntry
		var published []struct {
			ID, Name string
			Position int
		}
		if e = rows.Scan(&l.ID, &l.Name, &l.Address, &l.ServerName, &revision, &group, &published, &entries); e != nil {
			return nil, e
		}
		assignEntrances(&l, q.device, entries)
		revisions = append(revisions, revision)
		nw.Lines = append(nw.Lines, l)
		if group != "" {
			add(group, "", l.ID, 100000)
		}
		for _, pub := range published {
			add(pub.ID, pub.Name, l.ID, pub.Position)
		}
	}
	if e = rows.Err(); e != nil {
		return nil, e
	}
	if len(nw.Lines) == 0 {
		rows.Close()
		e = s.DB.QueryRow(q, `SELECT CASE WHEN a.plan_id='未开通' THEN 'no_plan' WHEN a.expires<=$2 THEN 'expired'
 WHEN a.used>=(p.quota+a.bonus_bytes) THEN 'quota_exhausted'
 WHEN NOT EXISTS(SELECT FROM authorized_account_lines u JOIN lines l ON l.id=u.line_id WHERE u.account_id=a.id AND l.enabled AND l.retired_at IS NULL) THEN 'no_authorized_line'
 ELSE 'temporarily_unavailable' END FROM accounts a JOIN plans p ON p.id=a.plan_id WHERE a.id=$1`, q.account, time.Now().Unix()).Scan(&nw.Unavailable)
		if e != nil {
			return nil, e
		}
	}
	// Filter before computing the ETag so existing installations refresh as well.
	nw.Groups = nw.SelectableGroups()
	slices.SortStableFunc(nw.Groups, func(a, b api.Group) int {
		if d := cmp.Compare(positions[a.ID], positions[b.ID]); d != 0 {
			return d
		}
		return cmp.Compare(a.Name, b.Name)
	})
	// Include published revisions even if a weight or routing-policy edit
	// happened to produce the same address order for this device.
	b, _ := json.Marshal(struct {
		Data      api.Network
		Revisions []int64
	}{nw, revisions})
	nw.Version = api.Hash(b)
	return &nw, nil
}
func (s *Server) network(q *request) (any, error) {
	// An authenticated conditional request is activity even when it returns 304.
	if _, err := s.DB.Exec(q, `UPDATE devices SET last_seen=$2,platform=coalesce(nullif($3,''),platform)
 WHERE id=$1 AND NOT revoked AND last_seen<=$2-300`, q.device, time.Now().Unix(), reportedPlatform(q)); err != nil {
		return nil, err
	}
	nw, e := s.networkData(q)
	if e != nil {
		return nil, e
	}
	version := nw.Version
	tag := "\"" + version + "\""
	q.w.Header().Set("ETag", tag)
	if q.r.Header.Get("If-None-Match") == tag {
		q.w.WriteHeader(304)
		return nil, nil
	}
	return nw, nil
}
func (s *Server) grant(q *request) (any, error) {
	var req api.RequestGrant
	if q.decode(&req) != nil || !shortName.MatchString(req.Line) {
		return nil, bad
	}
	now := time.Now().Unix()
	c := api.Claims{ID: id(), Line: req.Line, Issued: now, Device: q.device, Account: q.account, Key: api.Hash(q.key)}
	// Take the entry labels and authorization from the same statement snapshot.
	var paths map[string]string
	var hybrid bool
	err := s.DB.QueryRow(q, `WITH eligible AS (
 SELECT n->>'address' AS endpoint,n->>'id' AS entry FROM route_jobs j
 CROSS JOIN LATERAL jsonb_array_elements(j.plan->'nodes') n
 WHERE j.state='active' AND j.line_id=$4 AND coalesce(j.plan->'input'->>'delivery','')<>'gtm' AND (
  (j.plan->'input'->>'mode'='direct' AND n->>'role'='exit') OR
  (n->>'role'='front' AND EXISTS(SELECT 1 FROM route_entries e WHERE e.line_id=j.line_id AND e.address=n->>'address')))
), issued AS (INSERT INTO grants(id,session_digest,line_id,agent_id,expires,period,rate_bp,entry_ids)
 SELECT $1,t.digest,l.id,l.agent_id,least(a.expires,t.expires,$2),a.period,l.rate_bp,
 ARRAY(SELECT entry FROM eligible ORDER BY entry)
 FROM sessions t JOIN devices d ON d.id=t.device_id JOIN accounts a ON a.id=d.account_id
 JOIN plans p ON p.id=a.plan_id JOIN authorized_account_lines pl ON pl.account_id=a.id
 JOIN available_lines l ON l.id=pl.line_id JOIN agents ag ON ag.id=l.agent_id
 JOIN lines locked ON locked.id=l.id AND locked.revision=l.revision
 WHERE t.digest=$3 AND l.id=$4 AND a.expires>$5 AND t.expires>$5 AND NOT t.revoked AND NOT d.revoked
 AND NOT a.suspended AND a.used<(p.quota+a.bonus_bytes) AND l.enabled AND ag.enabled FOR SHARE OF a,locked
 RETURNING agent_id,expires,line_id)
 SELECT i.agent_id,i.expires,
 coalesce((SELECT j.plan->>'landing_source' FROM route_jobs j WHERE j.line_id=i.line_id AND j.state='active'),''),
 (SELECT jsonb_object_agg(endpoint,entry) FROM eligible),
 EXISTS(SELECT 1 FROM route_jobs j WHERE j.line_id=i.line_id AND j.state='active' AND j.plan->'input'->>'delivery'='hybrid')
 FROM issued i`, c.ID, now+int64(s.TTL/time.Second), q.token, c.Line, now).Scan(&c.Agent, &c.Expires, &c.PolicyLine, &paths, &hybrid)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, api.Error{Code: "no_access"}
	}
	if err != nil {
		return nil, err
	}
	g := api.Grant{ID: c.ID, Expires: c.Expires}
	if len(paths) == 1 && !hybrid {
		for _, entry := range paths {
			c.Entrance = entry
		}
	}
	g.Token = c.Sign(s.Key)
	if len(paths) > 1 || hybrid {
		// Don't reveal additional endpoints in the grant response. A legacy
		// multi-entry connection remains unattributed rather than guessed.
		g.Via = make(map[string][]byte, len(paths))
		for address, entry := range paths {
			c.Entrance = entry
			g.Via[api.Hash([]byte(address))] = c.Sign(s.Key)
		}
	}
	return g, nil
}

func (s *Server) state(q *request) (any, error) {
	rows, e := s.DB.Query(q, `SELECT g.id FROM grants g
 JOIN sessions t ON g.session_digest=t.digest JOIN devices d ON d.id=t.device_id
 JOIN accounts a ON d.account_id=a.id JOIN plans p ON a.plan_id=p.id
 JOIN lines l ON l.id=g.line_id JOIN authorized_account_lines pl ON pl.line_id=l.id AND pl.account_id=a.id
 WHERE g.agent_id=$1 AND l.agent_id=g.agent_id AND g.expires>$2 AND g.period=a.period
 AND t.expires>$2 AND NOT t.revoked AND NOT d.revoked AND l.enabled
 AND NOT a.suspended AND a.expires>$2 AND a.used<(p.quota+a.bonus_bytes)`, q.agent, time.Now().Unix())
	if e != nil {
		return nil, e
	}
	ids, e := pgx.CollectRows(rows, pgx.RowTo[string])
	return api.Snapshot{Active: ids}, e
}

func (s *Server) usage(q *request) (any, error) {
	var u api.Usage
	if q.decode(&u) != nil || (u.Entrance != "" && !shortName.MatchString(u.Entrance)) || !shortName.MatchString(u.ID) || !shortName.MatchString(u.Grant) || u.Up < 0 || u.Down < 0 || u.Up > 1<<50 || u.Down > 1<<50 || u.Up+u.Down == 0 {
		return nil, bad
	}
	// Revoked credentials can still have pending batches from before revocation.
	e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		var uid string
		var period, rate int64
		var entries []string
		if err := tx.QueryRow(q, `SELECT d.account_id,g.period,g.rate_bp,g.entry_ids FROM grants g JOIN sessions t ON g.session_digest=t.digest JOIN devices d ON t.device_id=d.id WHERE g.id=$1 AND g.agent_id=$2`, u.Grant, q.agent).Scan(&uid, &period, &rate, &entries); err != nil {
			return err
		}
		// Permit delayed receipts after retirement, but never attribute traffic
		// to a service belonging to a different deployment.
		if u.Entrance != "" && entries != nil && !slices.Contains(entries, u.Entrance) {
			return bad
		}
		if u.Entrance != "" && entries == nil {
			var valid bool
			e := tx.QueryRow(q, `SELECT EXISTS(SELECT 1 FROM machine_services src
 JOIN machine_services entry ON entry.agent_id=$2
 JOIN agents a ON a.id=entry.agent_id
 JOIN route_jobs j ON j.id=entry.job
 WHERE src.agent_id=$1 AND (src.job=entry.job OR EXISTS(
 SELECT 1 FROM jsonb_array_elements(j.plan->'nodes') n WHERE n->>'id'=src.agent_id AND n->>'role'='exit')) AND a.scope=
 CASE WHEN j.plan->'input'->>'mode'='direct' THEN 'exit' ELSE 'front' END)`, q.agent, u.Entrance).Scan(&valid)
			if e != nil {
				return e
			}
			if !valid {
				return bad
			}
		}
		tag, err := tx.Exec(q, `INSERT INTO usage_batches(agent_id,batch_id,grant_id,up,down,entrance) VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT DO NOTHING`, q.agent, u.ID, u.Grant, u.Up, u.Down, u.Entrance)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			var same bool
			if err = tx.QueryRow(q, `SELECT (grant_id=$3 AND up=$4 AND down=$5 AND entrance=$6) FROM usage_batches WHERE agent_id=$1 AND batch_id=$2`, q.agent, u.ID, u.Grant, u.Up, u.Down, u.Entrance).Scan(&same); err != nil {
				return err
			}
			if !same {
				return conflict
			}
			return nil
		}
		// Snapshot the price at authorization time. Carry fractional bytes
		// across batches and grants for the same customer and billing period.
		// Divide before multiplying so a maximum-size valid batch cannot overflow.
		raw := u.Up + u.Down
		billed := raw / 10000 * rate
		remainder := raw % 10000 * rate
		billed += remainder / 10000
		if extra := remainder % 10000; extra != 0 {
			var residue int64
			err = tx.QueryRow(q, `INSERT INTO usage_carry(account_id,period,fraction) VALUES($1,$2,$3)
                ON CONFLICT(account_id,period) DO UPDATE SET fraction=(usage_carry.fraction+excluded.fraction)%10000
                RETURNING fraction`, uid, period, extra).Scan(&residue)
			if err != nil {
				return err
			}
			if residue < extra {
				billed++
			}
		}
		if _, err = tx.Exec(q, "UPDATE usage_batches SET billed=$1 WHERE agent_id=$2 AND batch_id=$3", billed, q.agent, u.ID); err != nil {
			return err
		}
		_, err = tx.Exec(q, "UPDATE accounts SET used=used+$1 WHERE id=$2 AND period=$3", billed, uid, period)
		return err
	})
	return api.Result{OK: true}, e
}

func (s *Server) overview(q *request) (any, error) {
	// Display-only data. Connection requests still require a fresh device proof
	// and a separate authorization. No endpoint, trust material or grant here.
	var view api.WebOverview
	// Capture the version before reading. Any concurrent changes will retrigger a refresh.
	stamp, e := s.marketingStamp(q, time.Now().Unix())
	if e != nil {
		return nil, e
	}
	view.Marketing.Version = stamp
	options := map[string][]api.CouponOption{}
	for _, part := range []struct {
		call   reply
		accept func(any)
	}{
		{s.profile, func(v any) { view.Account = v.(api.Account) }},
		{s.wallet, func(v any) { view.Wallet = v.(api.Wallet) }},
		{func(r *request) (any, error) { return s.catalogFor(r, options) }, func(v any) { view.Store = v.([]api.CatalogItem) }},
		{s.coupons, func(v any) { view.Coupons = v.([]api.WalletCoupon) }},
		{s.devices, func(v any) { view.Devices = v.([]api.Device) }},
	} {
		data, e := part.call(q)
		if e != nil {
			return nil, e
		}
		part.accept(data)
	}
	a := view.Account
	now := time.Now().Unix()
	for i, c := range view.Coupons {
		if c.State != "available" {
			continue
		}
		if match := options[c.ID]; len(match) > 0 {
			view.Coupons[i].Options = match
		} else {
			view.Coupons[i].Blocked = "coupon_ineligible"
		}
	}
	if e := s.loadMarketing(q, &view, now); e != nil {
		return nil, e
	}
	active := a.Expires > now
	view.Summary = api.PlanSummary{Active: active, Days: max(0, (a.Expires-now+86399)/86400)}
	var origin string
	if err := s.DB.QueryRow(q, "SELECT coalesce(urls->>'member',urls->>'website','') FROM platform_origins WHERE singleton").Scan(&origin); err != nil {
		return nil, err
	}
	if origin != "" && view.Wallet.Code != "" {
		view.InviteURL = origin + "/#/register?invite=" + url.QueryEscape(view.Wallet.Code)
	}
	for _, p := range view.Store {
		if p.Plan == a.Plan {
			view.Summary.Renew = active && p.Renewable && p.Offer != nil && len(p.Offer.Periods) > 0
			view.Summary.Soon = view.Summary.Renew && view.Summary.Days <= 7
			view.Summary.Reset = active && slices.ContainsFunc(p.Prices, func(r api.Price) bool { return r.Months == 0 && r.Amount > 0 })
			view.CanAdvance = p.Advance && a.Used >= a.Quota-a.Quota/10 && a.ResetAt > time.Now().Unix() && a.Expires >= shift(a.ResetAt, 1)
		}
	}
	if q.r.URL.Path == "/v1/web/overview" {
		return view, nil
	}
	n, e := s.networkData(q)
	if e != nil {
		return nil, e
	}
	lines := make([]map[string]string, 0, len(n.Lines))
	for _, l := range n.Lines {
		lines = append(lines, map[string]string{"id": l.ID, "name": l.Name})
	}
	return struct {
		api.WebOverview
		Network map[string]any `json:"network"`
	}{view, map[string]any{"lines": lines, "groups": n.Groups, "version": n.Version, "unavailable": n.Unavailable}}, nil

}
