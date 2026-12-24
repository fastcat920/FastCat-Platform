package control

import (
	"bytes"
	"context"
	"encoding/json"
	"fastcat.local/platform/network/policy"
	"github.com/jackc/pgx/v5"
	"strings"
	"time"
)

type proxyRecord struct {
	ID      string       `json:"id"`
	Name    string       `json:"name"`
	Version int64        `json:"version"`
	Config  policy.Proxy `json:"config"`
}

func parseOutbound(raw string) (policy.Proxy, error) {
	var x struct {
		Tag      string
		Protocol string
		Settings struct {
			Servers []struct {
				Address  string
				Port     int
				Method   string
				Password string
				Level    int
				Email    string
				Users    []struct {
					User, Pass string
					Level      int
				}
			}
		}
	}
	d := json.NewDecoder(bytes.NewBufferString(raw))
	d.DisallowUnknownFields()
	if !json.Valid([]byte(raw)) || d.Decode(&x) != nil || len(x.Settings.Servers) != 1 {
		return policy.Proxy{}, bad
	}
	v := x.Settings.Servers[0]
	p := policy.Proxy{Address: v.Address, Port: v.Port, Protocol: x.Protocol, Method: v.Method, Password: v.Password}
	if len(v.Users) > 0 {
		if x.Protocol != "socks" || len(v.Users) != 1 || p.Password != "" {
			return p, bad
		}
		p.User = v.Users[0].User
		p.Password = v.Users[0].Pass
	}
	if !p.Valid() {
		return p, bad
	}
	return p, nil
}

type channelReader interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func (s *Server) proxyConfig(ctx context.Context, db channelReader, key string) (policy.Proxy, error) {
	var data []byte
	var out policy.Proxy
	if err := db.QueryRow(ctx, "SELECT secret FROM native_proxies WHERE id=$1", key).Scan(&data); err != nil {
		return out, err
	}
	plain, err := s.proxyCipher().Open(nil, nil, data, []byte(key))
	if err != nil || json.Unmarshal(plain, &out) != nil || !out.Valid() {
		return out, bad
	}
	return out, nil
}
func (s *Server) proxyList(q *request) (any, error) {
	rows, err := s.DB.Query(q, "SELECT id,name,version,public FROM native_proxies ORDER BY name")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[proxyRecord])
}
func (s *Server) proxySave(q *request) (any, error) {
	var v struct {
		proxyRecord
		Import string
		Keep   bool
	}
	if q.decode(&v) != nil {
		return nil, bad
	}
	v.Name = strings.TrimSpace(v.Name)
	if v.Name == "" || len(v.Name) > 160 || v.Version < 0 {
		return nil, bad
	}
	if v.Version == 0 {
		v.ID = "px-" + id()[:16]
	} else if !hostID.MatchString(v.ID) {
		return nil, bad
	}
	if v.Import != "" {
		p, e := parseOutbound(v.Import)
		if e != nil {
			return nil, bad
		}
		v.Config = p
	}
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if err := lockPlan(q, tx); err != nil {
			return err
		}
		if v.Keep && v.Import == "" && v.Version > 0 {
			old, e := s.proxyConfig(q, tx, v.ID)
			if e != nil {
				return e
			}
			if v.Config.Address != old.Address || v.Config.Port != old.Port || v.Config.Protocol != old.Protocol || v.Config.User != old.User || v.Config.Method != old.Method {
				return bad
			}
			v.Config.Password = old.Password
		}
		if !v.Config.Valid() {
			return bad
		}
		raw, _ := json.Marshal(v.Config)
		secret := s.proxyCipher().Seal(nil, nil, raw, []byte(v.ID))
		v.Config.Password = ""
		query := "INSERT INTO native_proxies(id,name,public,secret,version) VALUES($1,$2,$3,$4,$5::bigint+1) RETURNING version"
		if v.Version > 0 {
			query = "UPDATE native_proxies SET name=$2,public=$3,secret=$4,version=version+1 WHERE id=$1 AND version=$5 RETURNING version"
		}
		return tx.QueryRow(q, query, v.ID, v.Name, v.Config, secret, v.Version).Scan(&v.Version)
	})
	if err == pgx.ErrNoRows {
		err = conflict
	}
	return v.proxyRecord, err
}
func (s *Server) proxyRemove(q *request) (any, error) {
	return s.removeTemplate(q, `DELETE FROM native_proxies WHERE id=$1 AND version=$2 AND NOT EXISTS(SELECT FROM egress_policies WHERE fallback='proxy:'||$1 OR rules @> jsonb_build_array(jsonb_build_object('action','proxy:'||$1)))`)
}
func (s *Server) proxyProbe(q *request) (any, error) {
	p, e := s.proxyConfig(q, s.DB, q.r.PathValue("id"))
	if e != nil {
		return nil, bad
	}
	ctx, cancel := context.WithTimeout(q, 9*time.Second)
	defer cancel()
	return map[string]bool{"ok": p.Probe(ctx) == nil}, nil
}
