package control

import (
	"crypto/rand"
	"errors"
	"fastcat.local/platform/api"
	"fmt"
	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"
	"math/big"
	"net/http"
	"strings"
	"time"
)

func (s *Server) accessRoutes(m *http.ServeMux) {
	m.HandleFunc("POST /v1/auth/register", s.wrap(s.signup, "login"))
	m.HandleFunc("POST /v1/auth/web", s.wrap(s.login, "login"))
	m.HandleFunc("POST /v1/auth/password", s.wrap(s.password, "user"))
	m.HandleFunc("POST /v1/auth/qr/start", s.wrap(s.beginQR, "login"))
	m.HandleFunc("POST /v1/auth/qr/approve", s.wrap(s.approveQR, "device"))
	m.HandleFunc("POST /v1/auth/qr/claim", s.wrap(s.claimQR, "claim"))
	m.HandleFunc("GET /v1/auth/qr/{id}", s.wrap(s.describeQR, "device"))
}
func (s *Server) signup(q *request) (any, error) {
	var v api.Signup
	if s.SignupPlan == "" {
		return nil, forbidden
	}
	if q.decode(&v) != nil || email(v.Email) == "" || len(v.Password) < 10 || len(v.Password) > 72 || len(v.Invite) > 48 {
		return nil, bad
	}
	h, e := bcrypt.GenerateFromPassword([]byte(v.Password), bcrypt.DefaultCost)
	if e != nil {
		return nil, e
	}
	tag, e := s.DB.Exec(q, `INSERT INTO accounts(id,email,secret,plan_id,expires,inviter,invite_code)
 SELECT $1,$2,$3,$4,0,(SELECT id FROM accounts WHERE invite_code=$5 AND NOT suspended),$6
 WHERE $5='' OR EXISTS(SELECT 1 FROM accounts WHERE invite_code=$5 AND NOT suspended)`, id(), email(v.Email), h, s.SignupPlan, strings.ToLower(v.Invite), id()[:12])
	if e == nil && tag.RowsAffected() != 1 {
		return nil, bad
	}
	return api.Result{OK: true}, e
}
func (s *Server) webSession(q *request, uid string, hash, pub []byte) (api.Session, error) {
	// The management website is deliberately outside the VPN device table.
	session := api.Session{Token: id(), Expires: time.Now().Add(8 * time.Hour).Unix()}
	tag, e := s.DB.Exec(q, `INSERT INTO web_sessions(digest,account_id,public_key,expires)
 SELECT $1,id,$2,$3 FROM accounts WHERE id=$4 AND secret=$5 AND NOT suspended FOR SHARE`, api.Hash([]byte(session.Token)), pub, session.Expires, uid, hash)
	if e == nil && tag.RowsAffected() == 0 {
		return api.Session{}, unauthorized
	}
	return session, e
}
func (s *Server) password(q *request) (any, error) {
	var v api.PasswordChange
	if q.decode(&v) != nil || len(v.New) < 10 || len(v.New) > 72 || len(v.Old) > 72 || v.New == v.Old {
		return nil, bad
	}
	var old []byte
	if e := s.DB.QueryRow(q, "SELECT secret FROM accounts WHERE id=$1", q.account).Scan(&old); e != nil {
		return nil, e
	}
	if bcrypt.CompareHashAndPassword(old, []byte(v.Old)) != nil {
		return nil, unauthorized
	}
	next, e := bcrypt.GenerateFromPassword([]byte(v.New), bcrypt.DefaultCost)
	if e != nil {
		return nil, e
	}
	e = pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		tag, e := tx.Exec(q, "UPDATE accounts SET secret=$1,rekey=false,management_revision=management_revision+1 WHERE id=$2 AND secret=$3 AND NOT suspended", next, q.account, old)
		if e != nil {
			return e
		}
		if tag.RowsAffected() != 1 {
			return conflict
		}
		return invalidateIdentity(q, tx, q.account, false)
	})
	return api.Result{OK: true}, e
}
func (s *Server) beginQR(q *request) (any, error) {
	var start api.QRStart
	if q.decode(&start) != nil || strings.TrimSpace(start.Name) == "" || len(start.Name) > 96 || strings.ContainsAny(start.Name, "\r\n\t") {
		return nil, bad
	}
	if e := s.proof(q, start.Public, ""); e != nil {
		return nil, e
	}
	n, e := rand.Int(rand.Reader, big.NewInt(1000000))
	if e != nil {
		return nil, e
	}
	r := api.QR{ID: id(), Name: start.Name, Check: fmt.Sprintf("%06d", n), Expires: time.Now().Add(120 * time.Second).Unix()}
	_, e = s.DB.Exec(q, `INSERT INTO qr_sessions(id,name,check_code,expires,public_key) VALUES($1,$2,$3,$4,$5)`, r.ID, r.Name, r.Check, r.Expires, start.Public)
	return r, e
}
func (s *Server) describeQR(q *request) (any, error) {
	var v api.QR
	e := s.DB.QueryRow(q, `SELECT id,name,check_code,expires FROM qr_sessions WHERE id=$1 AND expires>$2 AND approver IS NULL`, q.r.PathValue("id"), time.Now().Unix()).Scan(&v.ID, &v.Name, &v.Check, &v.Expires)
	if errors.Is(e, pgx.ErrNoRows) {
		return nil, api.Error{Code: "qr_expired"}
	}
	return v, e
}
func (s *Server) approveQR(q *request) (any, error) {
	var request api.QRApproval
	if q.decode(&request) != nil || len(request.Check) != 6 {
		return nil, bad
	}
	tag, e := s.DB.Exec(q, `UPDATE qr_sessions SET approver=$3 WHERE id=$1 AND check_code=$2 AND approver IS NULL AND expires>$4`, request.ID, request.Check, q.token, time.Now().Unix())
	if e == nil && tag.RowsAffected() != 1 {
		return nil, conflict
	}
	return api.Result{OK: true}, e
}
func (s *Server) claimQR(q *request) (any, error) {
	var v api.Code
	if q.decode(&v) != nil || len(v.Code) != 48 {
		return nil, bad
	}
	var public []byte
	var name string
	var approved bool
	now := time.Now().Unix()
	if e := s.DB.QueryRow(q, "SELECT public_key,name,approver IS NOT NULL FROM qr_sessions WHERE id=$1 AND expires>$2", v.Code, now).Scan(&public, &name, &approved); e != nil {
		return nil, e
	}
	if e := s.proof(q, public, ""); e != nil {
		return nil, e
	}
	if !approved {
		return nil, api.Error{Code: "pending"}
	}
	var result api.Session
	e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		var uid, approval string
		var hash []byte
		e := tx.QueryRow(q, `SELECT a.id,a.secret,s.digest FROM qr_sessions r JOIN sessions s ON s.digest=r.approver
  JOIN devices d ON s.device_id=d.id JOIN accounts a ON a.id=d.account_id
  WHERE r.id=$1 AND r.expires>$2 AND s.expires>$2 AND NOT s.revoked AND NOT d.revoked AND NOT a.suspended FOR UPDATE OF a,r`, v.Code, now).Scan(&uid, &hash, &approval)
		if e != nil {
			return e
		}
		var valid bool
		e = tx.QueryRow(q, "SELECT NOT revoked AND expires>$2 FROM sessions WHERE digest=$1 FOR UPDATE", approval, now).Scan(&valid)
		if e != nil || !valid {
			return unauthorized
		}
		tag, e := tx.Exec(q, "DELETE FROM qr_sessions WHERE id=$1 AND expires>$2", v.Code, time.Now().Unix())
		if e != nil {
			return e
		}
		if tag.RowsAffected() != 1 {
			return conflict
		}
		return enrollLocked(q, tx, uid, hash, name, public, &result)
	})
	if errors.Is(e, pgx.ErrNoRows) {
		return nil, unauthorized
	}
	return result, e
}
