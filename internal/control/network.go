package control

import (
	"encoding/json"
	"errors"
	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
	"time"
)

func (s *Server) networkData(q *request) (*api.Network, error) {
	rows, e := s.DB.Query(q, `SELECT l.id,l.name,l.address,l.server_name,COALESCE(pt.group_id,''),
 COALESCE((SELECT jsonb_agg(jsonb_build_object('address',e.address,'strategy',e.strategy,'weight',e.weight) ORDER BY e.branch) FROM route_entries e WHERE e.line_id=l.id),'[]'::jsonb)
 FROM accounts a
 JOIN plans p ON a.plan_id=p.id JOIN plan_lines pl ON pl.plan_id=p.id
 JOIN available_lines l ON pl.line_id=l.id JOIN agents ag ON l.agent_id=ag.id LEFT JOIN line_paths pt ON pt.line_id=l.id
 WHERE a.id=$1 AND NOT a.suspended AND a.expires>$2 AND a.used<p.quota AND ag.enabled AND l.enabled ORDER BY l.name,l.id`, q.account, time.Now().Unix())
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
	for rows.Next() {
		var l api.Line
		var group string
		var entries []routeEntry
		if e = rows.Scan(&l.ID, &l.Name, &l.Address, &l.ServerName, &group, &entries); e != nil {
			return nil, e
		}
		assignEntrances(&l, q.device, entries)
		nw.Lines = append(nw.Lines, l)
		if group != "" {
			i, ok := groups[group]
			if !ok {
				i = len(nw.Groups)
				groups[group] = i
				nw.Groups = append(nw.Groups, api.Group{ID: group})
			}
			nw.Groups[i].Lines = append(nw.Groups[i].Lines, l.ID)
		}
	}
	if e = rows.Err(); e != nil {
		return nil, e
	}
	b, _ := json.Marshal(nw)
	nw.Version = api.Hash(b)
	return &nw, nil
}
func (s *Server) network(q *request) (any, error) {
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
	err := s.DB.QueryRow(q, `INSERT INTO grants(id,session_digest,line_id,agent_id,expires,period,rate_bp)
 SELECT $1,t.digest,l.id,l.agent_id,least(a.expires,t.expires,$2),a.period,l.rate_bp
 FROM sessions t JOIN devices d ON d.id=t.device_id JOIN accounts a ON a.id=d.account_id
 JOIN plans p ON p.id=a.plan_id JOIN plan_lines pl ON pl.plan_id=p.id
 JOIN available_lines l ON l.id=pl.line_id JOIN agents ag ON ag.id=l.agent_id
 JOIN lines locked ON locked.id=l.id AND locked.revision=l.revision
 WHERE t.digest=$3 AND l.id=$4 AND a.expires>$5 AND t.expires>$5 AND NOT t.revoked AND NOT d.revoked
 AND NOT a.suspended AND a.used<p.quota AND l.enabled AND ag.enabled FOR SHARE OF locked
 RETURNING agent_id,expires`, c.ID, now+int64(s.TTL/time.Second), q.token, c.Line, now).Scan(&c.Agent, &c.Expires)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, api.Error{Code: "no_access"}
	}
	if err != nil {
		return nil, err
	}
	return api.Grant{ID: c.ID, Expires: c.Expires, Token: c.Sign(s.Key)}, nil
}

func (s *Server) state(q *request) (any, error) {
	rows, e := s.DB.Query(q, `SELECT g.id FROM grants g
 JOIN sessions t ON g.session_digest=t.digest JOIN devices d ON d.id=t.device_id
 JOIN accounts a ON d.account_id=a.id JOIN plans p ON a.plan_id=p.id
 JOIN lines l ON l.id=g.line_id JOIN plan_lines pl ON pl.line_id=l.id AND pl.plan_id=p.id
 WHERE g.agent_id=$1 AND l.agent_id=g.agent_id AND g.expires>$2 AND g.period=a.period
 AND t.expires>$2 AND NOT t.revoked AND NOT d.revoked AND l.enabled
 AND NOT a.suspended AND a.expires>$2 AND a.used<p.quota`, q.agent, time.Now().Unix())
	if e != nil {
		return nil, e
	}
	ids, e := pgx.CollectRows(rows, pgx.RowTo[string])
	return api.Snapshot{Active: ids}, e
}

func (s *Server) usage(q *request) (any, error) {
	var u api.Usage
	if q.decode(&u) != nil || !shortName.MatchString(u.ID) || !shortName.MatchString(u.Grant) || u.Up < 0 || u.Down < 0 || u.Up > 1<<50 || u.Down > 1<<50 || u.Up+u.Down == 0 {
		return nil, bad
	}
	// Revoked credentials can still have pending batches from before revocation.
	e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		var uid string
		var period, rate int64
		if err := tx.QueryRow(q, `SELECT d.account_id,g.period,g.rate_bp FROM grants g JOIN sessions t ON g.session_digest=t.digest JOIN devices d ON t.device_id=d.id WHERE g.id=$1 AND g.agent_id=$2`, u.Grant, q.agent).Scan(&uid, &period, &rate); err != nil {
			return err
		}
		tag, err := tx.Exec(q, `INSERT INTO usage_batches(agent_id,batch_id,grant_id,up,down) VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, q.agent, u.ID, u.Grant, u.Up, u.Down)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			var same bool
			if err = tx.QueryRow(q, `SELECT (grant_id=$3 AND up=$4 AND down=$5) FROM usage_batches WHERE agent_id=$1 AND batch_id=$2`, q.agent, u.ID, u.Grant, u.Up, u.Down).Scan(&same); err != nil {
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
	for _, part := range []struct {
		call   reply
		accept func(any)
	}{
		{s.profile, func(v any) { view.Account = v.(api.Account) }},
		{s.wallet, func(v any) { view.Wallet = v.(api.Wallet) }},
		{s.catalog, func(v any) { view.Store = v.([]api.CatalogItem) }},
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
	for _, p := range view.Store {
		if p.Plan == a.Plan {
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
	}{view, map[string]any{"lines": lines, "groups": n.Groups, "version": n.Version}}, nil

}
