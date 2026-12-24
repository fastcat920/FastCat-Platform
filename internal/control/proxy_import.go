package control

import (
	"bytes"
	"encoding/json"
	"fastcat.local/platform/api"
	"fastcat.local/platform/network/policy"
	"github.com/jackc/pgx/v5"
	"strings"
)

// Import FCBoard rows as a single transaction. Each distinct inline
// outbound is extracted once. No original JSON is written to route jobs.
func (s *Server) importBoard(q *request) (any, error) {
	var rows []struct {
		Remarks string          `json:"remarks"`
		Match   json.RawMessage `json:"match"`
		Action  string          `json:"action"`
		Value   json.RawMessage `json:"action_value"`
	}
	if q.decode(&rows) != nil || len(rows) == 0 || len(rows) > 32 {
		return nil, bad
	}
	created := map[policy.Proxy]string{}
	ids := []string{}
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if e := lockPlan(q, tx); e != nil {
			return e
		}
		for _, row := range rows {
			name := strings.TrimSpace(row.Remarks)
			if name == "" || len(name) > 160 || row.Action == "group" {
				return bad
			}
			b := &api.BoardRoute{Action: row.Action}
			if len(row.Match) > 0 && json.Unmarshal(row.Match, &b.Match) != nil {
				var text string
				if json.Unmarshal(row.Match, &text) != nil {
					return bad
				}
				b.Match = strings.Split(text, "\n")
			}
			if len(row.Value) > 0 && json.Unmarshal(row.Value, &b.Value) != nil {
				b.Value = string(row.Value)
			}
			b.Value = strings.TrimSpace(b.Value)
			if row.Action == "route" || row.Action == "route_ip" || row.Action == "default_out" {
				if !bytes.HasPrefix([]byte(b.Value), []byte("{")) {
					return bad
				}
				if cfg, e := parseOutbound(b.Value); e == nil {
					key, ok := created[cfg]
					if !ok {
						key = "px-" + id()[:16]
						data, _ := json.Marshal(cfg)
						sealed := s.proxyCipher().Seal(nil, nil, data, []byte(key))
						public := cfg
						public.Password = ""
						if _, e := tx.Exec(q, "INSERT INTO native_proxies(id,name,public,secret,version) VALUES($1,$2,$3,$4,1)", key, name+" · "+key[3:9], public, sealed); e != nil {
							return e
						}
						created[cfg] = key
					}
					b.Value = "proxy:" + key
				}
			}
			p := api.EgressPolicy{ID: "policy-" + id()[:14], Name: name, Board: b}
			if compileBoard(&p) != nil || b.Unsupported != "" {
				return bad
			}
			if _, _, err := policyRefs(p); err != nil {
				return err
			}
			if _, e := tx.Exec(q, "INSERT INTO egress_policies(id,name,fallback,dns,rules,version,board) VALUES($1,$2,$3,$4,$5,1,$6)", p.ID, name, p.Default, p.DNS, p.Rules, b); e != nil {
				return e
			}
			ids = append(ids, p.ID)
		}
		return nil
	})
	return map[string]int{"rules": len(ids), "outlets": len(created)}, err
}
