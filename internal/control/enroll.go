package control

import (
	"crypto/ed25519"
	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
	"regexp"
	"time"
)

var hostID = regexp.MustCompile("^[a-z0-9]([a-z0-9-]{0,46}[a-z0-9])?$")

func (s *Server) inviteHost(q *request) (any, error) {
	var r api.EnrollRequest
	if s.CA == nil || q.decode(&r) != nil || !hostID.MatchString(r.ID) {
		return nil, bad
	}
	switch r.Role {
	case "front", "exit", "tunnel", "outlet":
	default:
		return nil, bad
	}
	inv := api.Invitation{Token: id(), Expires: time.Now().Add(10 * time.Minute).Unix()}
	tag, e := s.DB.Exec(q, `INSERT INTO host_enrollments(id,scope,digest,expires)
 SELECT $1,$2,$3,$4 WHERE NOT EXISTS(SELECT 1 FROM agents WHERE id=$1)
 ON CONFLICT(id) DO UPDATE SET digest=excluded.digest,scope=excluded.scope,expires=excluded.expires,quick=NULL`, r.ID, r.Role, api.Hash([]byte(inv.Token)), inv.Expires)
	if e == nil && tag.RowsAffected() != 1 {
		return nil, conflict
	}
	return inv, e
}
func (s *Server) redeemHost(q *request) (any, error) {
	var r api.Redeem
	if s.CA == nil || q.decode(&r) != nil || len(r.Token) != 48 || len(r.CSR) > 2048 {
		return nil, bad
	}
	var result api.Identity
	e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		var quick []byte
		e := tx.QueryRow(q, "DELETE FROM host_enrollments WHERE digest=$1 AND expires>$2 RETURNING id,scope,quick", api.Hash([]byte(r.Token)), time.Now().Unix()).Scan(&result.ID, &result.Role, &quick)
		if e != nil {
			return e
		}
		result.Leaf, e = s.CA.Issue(result.ID, result.Role, r.CSR)
		if e != nil {
			return bad
		}
		result.Secret = id()
		result.GrantKey = s.Key.Public().(ed25519.PublicKey)
		result.Root = s.CA.Root.Raw
		_, e = tx.Exec(q, "INSERT INTO agents(id,scope,secret_hash) VALUES($1,$2,$3)", result.ID, result.Role, api.Hash([]byte(result.Secret)))
		if e == nil && quick != nil {
			if result.Role == "host" {
				return enrollMachine(q, tx, result.ID, quick)
			}
			if result.Role == "front" {
				return provisionFront(q, tx, result.ID, quick)
			}
			return provisionExit(q, tx, result.ID, quick)
		}
		return e
	})
	return result, e
}

func (s *Server) renewHost(q *request) (any, error) {
	var r api.Redeem
	if s.CA == nil || q.decode(&r) != nil || r.Token != "" || len(r.CSR) > 2048 {
		return nil, bad
	}
	result := api.Identity{ID: q.agent, Root: s.CA.Root.Raw, GrantKey: s.Key.Public().(ed25519.PublicKey)}
	if e := s.DB.QueryRow(q, "SELECT scope FROM agents WHERE id=$1 AND scope<>'' AND enabled", q.agent).Scan(&result.Role); e != nil {
		return nil, e
	}
	leaf, e := s.CA.Issue(result.ID, result.Role, r.CSR)
	if e != nil {
		return nil, bad
	}
	result.Leaf = leaf
	return result, nil
}
