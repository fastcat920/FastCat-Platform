package control

import (
	"encoding/json"
	"fastcat.local/platform/api"
	"fastcat.local/platform/network/policy"
	"fastcat.local/platform/network/service"
	"github.com/jackc/pgx/v5"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"time"
)

type directExit struct {
	Source   string        `json:"source,omitempty"`
	Revision int64         `json:"revision,omitempty"`
	ID       string        `json:"id"`
	Name     string        `json:"name"`
	Host     string        `json:"host"`
	Port     int           `json:"port"`
	Plans    []string      `json:"plans"`
	Rate     int           `json:"rate_bp"`
	Policy   policy.Config `json:"policy"`
}

func (v directExit) spec() ([]byte, error) {
	listen := "0.0.0.0"
	if ip, e := netip.ParseAddr(v.Host); e == nil {
		if ip.Zone() != "" || !ip.IsGlobalUnicast() || ip.IsPrivate() {
			return nil, bad
		}
		if ip.Is6() {
			listen = "::"
		}
	} else {
		if len(v.Host) > 253 {
			return nil, bad
		}
		for _, part := range strings.Split(v.Host, ".") {
			if len(part) > 63 || part == "" || part[0] == '-' || part[len(part)-1] == '-' || strings.IndexFunc(part, func(c rune) bool { return !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') }) >= 0 {
				return nil, bad
			}
		}
	}
	b, e := json.Marshal(service.Spec{Role: "exit", Listen: net.JoinHostPort(listen, strconv.Itoa(v.Port)), ProbeName: api.AgentName(v.ID, "exit"), Policies: map[string]policy.Config{v.ID: v.Policy}})
	if e != nil {
		return nil, e
	}
	if _, e = service.Parse(b); e != nil {
		return nil, bad
	}
	return b, nil
}
func (s *Server) quickExit(q *request) (any, error) {
	var v directExit
	if s.CA == nil || q.decode(&v) != nil {
		return nil, bad
	}
	v.Name = strings.TrimSpace(v.Name)
	v.Host = strings.ToLower(strings.TrimSpace(v.Host))
	if !hostID.MatchString(v.ID) || len(v.Name) < 1 || len(v.Name) > 160 || v.Port < 1024 || v.Port > 65535 || v.Rate < 100 || v.Rate > 100000 || len(v.Plans) < 1 || len(v.Plans) > 1000 {
		return nil, bad
	}
	for _, p := range v.Plans {
		if !shortName.MatchString(p) {
			return nil, bad
		}
	}
	role := "exit"
	if q.r.Pattern == "POST /v1/admin/quick-fronts" {
		role = "front"
		if !shortName.MatchString(v.Source) || v.Revision < 1 {
			return nil, bad
		}
		v.Policy = policy.Config{Default: "direct"}
		var ok bool
		if err := s.DB.QueryRow(q, "SELECT EXISTS("+directSource+")", v.Source, v.Revision).Scan(&ok); err != nil {
			return nil, err
		}
		if !ok {
			return nil, conflict
		}
	} else if v.Source != "" || v.Revision != 0 {
		return nil, bad
	}
	if _, err := v.spec(); err != nil {
		return nil, err
	}
	now := time.Now()
	inv := api.Invitation{Token: id(), Expires: now.Add(10 * time.Minute).Unix()}
	tag, e := s.DB.Exec(q, `INSERT INTO host_enrollments AS h(id,scope,digest,expires,quick)
 SELECT $1,$7,$2,$3,$4 WHERE NOT EXISTS(SELECT 1 FROM agents WHERE id=$1) AND NOT EXISTS(SELECT 1 FROM lines WHERE id=$1)
 AND (SELECT count(*) FROM plans WHERE id=ANY($5::text[]))=cardinality($5::text[])
 ON CONFLICT(id) DO UPDATE SET digest=excluded.digest,scope=excluded.scope,expires=excluded.expires,quick=excluded.quick WHERE h.expires<=$6`, v.ID, api.Hash([]byte(inv.Token)), inv.Expires, v, v.Plans, now.Unix(), role)
	if e == nil && tag.RowsAffected() != 1 {
		return nil, conflict
	}
	return inv, e
}

// Consume the invitation, issue the identity and bind the first revision atomically.
func provisionExit(q *request, tx pgx.Tx, agent string, raw []byte) error {
	var v directExit
	if json.Unmarshal(raw, &v) != nil || v.ID != agent {
		return bad
	}
	spec, e := v.spec()
	if e != nil {
		return e
	}
	if _, e = tx.Exec(q, "INSERT INTO lines(id,name,address,server_name,agent_id,rate_bp) VALUES($1,$2,$3,$4,$1,$5)", agent, v.Name, net.JoinHostPort(v.Host, strconv.Itoa(v.Port)), api.AgentName(agent, "exit"), v.Rate); e != nil {
		return e
	}
	if _, e = tx.Exec(q, "INSERT INTO plan_lines(plan_id,line_id) SELECT unnest($2::text[]),$1", agent, v.Plans); e != nil {
		return e
	}
	if e = saveRevision(q, tx, api.Deployment{Agent: agent, Revision: 1, Spec: spec}); e != nil {
		return e
	}
	if _, e = tx.Exec(q, "INSERT INTO line_paths(line_id,group_id) VALUES($1,'')", agent); e != nil {
		return e
	}
	_, e = tx.Exec(q, "INSERT INTO path_hops(line_id,agent_id,pos,revision) VALUES($1,$1,0,1)", agent)
	return e
}
