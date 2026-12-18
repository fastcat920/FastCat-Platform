package control

import (
	"context"
	"crypto/subtle"
	_ "embed"
	"errors"
	"net/http"
	"strings"
	"time"

	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"
)

//go:embed staff.sql
var staffSchema string

func (s *Server) staffRoutes(m *http.ServeMux) {
	m.HandleFunc("POST /v1/staff/login", s.wrap(s.staffLogin, "login"))
	m.HandleFunc("GET /v1/admin/me", s.wrap(func(q *request) (any, error) { return q.staff, nil }, "admin"))
	m.HandleFunc("POST /v1/admin/logout", s.wrap(s.staffLogout, "admin"))
	m.HandleFunc("POST /v1/admin/staff", s.wrap(s.addStaff, "admin"))
	m.HandleFunc("GET /v1/admin/staff", s.wrap(s.listStaff, "admin"))
	m.HandleFunc("POST /v1/admin/staff/{id}/disable", s.wrap(s.disableStaff, "admin"))
	m.HandleFunc("GET /v1/admin/audit", s.wrap(s.auditLog, "admin"))
}

// Match the handler's registered pattern, never a path component or a role
// supplied by a caller. A new administrative route defaults to manager only.
func permitted(role, pattern string) bool {
	if role == "manager" {
		return true
	}
	switch pattern {
	case "GET /v1/admin/me", "POST /v1/admin/logout":
		return true
	case "POST /v1/admin/orders/{id}/cancel", "POST /v1/admin/orders/{id}/complete", "POST /v1/admin/orders/search", "POST /v1/admin/campaigns/preview", "POST /v1/admin/campaigns/issue", "GET /v1/admin/campaigns", "GET /v1/admin/refunds", "POST /v1/admin/reconcile", "GET /v1/admin/summary", "GET /v1/admin/catalog", "POST /v1/admin/lookup", "POST /v1/admin/benefits",
		"POST /v1/admin/coupons", "POST /v1/admin/gifts", "POST /v1/admin/withdrawals/{id}", "GET /v1/admin/withdrawals", "GET /v1/admin/withdrawals/{id}":
		return role == "finance"
	case "GET /v1/admin/lines/{id}/removal", "POST /v1/admin/lines/{id}/remove", "GET /v1/admin/agents/{id}/removal", "POST /v1/admin/agents/{id}/remove",
		"GET /v1/admin/maintenance", "POST /v1/admin/maintenance/preview", "POST /v1/admin/maintenance/apply", "POST /v1/admin/maintenance/{id}/cancel", "GET /v1/admin/machines/{id}/samples", "GET /v1/admin/machines/{id}/onboarding", "POST /v1/admin/routes/{id}/diagnose", "GET /v1/admin/egress", "POST /v1/admin/egress/save", "POST /v1/admin/egress/{id}/remove", "POST /v1/admin/routes/batch/preview", "POST /v1/admin/routes/batch/apply", "GET /v1/admin/front-pools", "POST /v1/admin/front-pools/save", "POST /v1/admin/front-pools/{id}/remove", "POST /v1/admin/routes/preview", "POST /v1/admin/routes/apply", "POST /v1/admin/routes/{id}/archive", "POST /v1/admin/routes/{id}/cancel", "GET /v1/admin/routes", "GET /v1/admin/machines", "POST /v1/admin/machines/invite", "POST /v1/admin/machines/{id}/change", "POST /v1/admin/machines/{id}/archive", "GET /v1/admin/operational-counts", "GET /v1/admin/network", "POST /v1/admin/lines/{id}/settings", "GET /v1/admin/deployments/{id}",
		"POST /v1/admin/deployments/preview", "POST /v1/admin/deployments/apply", "POST /v1/admin/enrollments/{id}/cancel",
		"POST /v1/admin/quick-fronts", "POST /v1/admin/quick-exits", "POST /v1/admin/enrollments", "POST /v1/admin/deployments", "GET /v1/admin/paths", "POST /v1/admin/paths", "GET /v1/admin/fleet", "POST /v1/admin/lines",
		"POST /v1/admin/cloud/preview", "POST /v1/admin/cloud/confirm", "POST /v1/admin/cloud/link", "GET /v1/admin/cloud", "POST /v1/admin/alerts/{id}/ack", "POST /v1/admin/cloud/{id}/reconcile", "POST /v1/admin/notices/{id}/retry":
		return role == "ops"
	case "POST /v1/admin/releases/preview", "GET /v1/admin/releases", "POST /v1/admin/releases", "GET /v1/admin/content", "POST /v1/admin/content":
		return role == "publisher"
	case "POST /v1/admin/support/ticket", "POST /v1/admin/support/draft", "GET /v1/admin/support", "POST /v1/admin/support/{id}/claim", "POST /v1/admin/support/{id}/close", "POST /v1/admin/support/{id}/release",
		"POST /v1/admin/support/{id}/diagnose", "POST /v1/admin/support/{id}/refresh", "POST /v1/admin/support/messages",
		"POST /v1/admin/support/send", "POST /v1/admin/support/read", "GET /v1/admin/support/files/{id}", "POST /v1/admin/support/suggest":
		return role == "support"
	}
	return false
}
func (s *Server) operator(q *request, token string) error {
	if subtle.ConstantTimeCompare([]byte(token), []byte(s.Admin)) == 1 && len(token) >= 32 {
		q.staff = api.Staff{ID: "bootstrap", Name: "部署管理员", Role: "manager", Enabled: true}
	} else {
		e := s.DB.QueryRow(q, `SELECT s.id,s.name,s.role,s.email,s.enabled,t.public_key FROM staff_sessions t JOIN staff s ON t.staff_id=s.id
   WHERE s.enabled AND t.digest=$1 AND t.expires>$2`, q.token, time.Now().Unix()).Scan(&q.staff.ID, &q.staff.Name, &q.staff.Role, &q.staff.Email, &q.staff.Enabled, &q.key)
		if e != nil {
			return e
		}
		if e = s.proof(q, q.key, token); e != nil {
			return e
		}
	}
	if !permitted(q.staff.Role, q.r.Pattern) {
		if e := s.auditStart(q, "denied"); e != nil {
			return e
		}
		return forbidden
	}
	return nil
}
func (s *Server) auditStart(q *request, outcome string) error {
	target := q.r.PathValue("id")
	if !shortName.MatchString(target) {
		target = ""
	}
	q.auditID = id()
	q.w.Header().Set("X-FCP-Request", q.auditID)
	_, e := s.DB.Exec(q, "INSERT INTO audit_events(id,actor,role,action,target,outcome) VALUES($1,$2,$3,$4,$5,$6)", q.auditID, q.staff.ID, q.staff.Role, q.r.Pattern, target, outcome)
	return e
}
func (s *Server) auditDone(q *request, err error) error {
	result := "ok"
	if err != nil {
		result = "failed"
	}
	// Finish the audit even when the client disconnects after committing.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(q), 3*time.Second)
	defer cancel()
	_, e := s.DB.Exec(ctx, "UPDATE audit_events SET outcome=$2 WHERE id=$1", q.auditID, result)
	return e
}
func (s *Server) auditLog(q *request) (any, error) {
	rows, e := s.DB.Query(q, "SELECT id,floor(extract(epoch FROM occurred))::bigint,actor,role,action,target,outcome,reason FROM audit_events ORDER BY occurred DESC LIMIT 200")
	if e != nil {
		return nil, e
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[api.Audit])
}

func validRole(role string) bool {
	switch role {
	case "manager", "finance", "ops", "support", "publisher":
		return true
	}
	return false
}
func (s *Server) addStaff(q *request) (any, error) {
	var v api.StaffWrite
	if q.decode(&v) != nil || email(v.Email) == "" || !validRole(v.Role) || len(v.Password) < 12 || len(v.Password) > 72 || strings.TrimSpace(v.Name) == "" || len(v.Name) > 90 {
		return nil, bad
	}
	key, e := bcrypt.GenerateFromPassword([]byte(v.Password), bcrypt.DefaultCost)
	if e != nil {
		return nil, e
	}
	v.Email = email(v.Email)
	r := api.Staff{ID: id(), Email: v.Email, Name: strings.TrimSpace(v.Name), Role: v.Role, Enabled: true}
	e = pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		_, e := tx.Exec(q, "INSERT INTO staff(id,email,name,role,secret) VALUES($1,$2,$3,$4,$5)", r.ID, r.Email, r.Name, r.Role, key)
		if e != nil {
			return e
		}
		_, e = tx.Exec(q, "UPDATE audit_events SET target=$2 WHERE id=$1", q.auditID, r.ID)
		return e
	})
	return r, e
}
func (s *Server) listStaff(q *request) (any, error) {
	rows, e := s.DB.Query(q, "SELECT id,email,name,role,enabled FROM staff ORDER BY email")
	if e != nil {
		return nil, e
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[api.Staff])
}
func (s *Server) disableStaff(q *request) (any, error) {
	uid := q.r.PathValue("id")
	if uid == q.staff.ID {
		return nil, forbidden
	}
	e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		// Concurrent managers must not disable each other and lock out the service.
		if _, e := tx.Exec(q, "SELECT pg_advisory_xact_lock(62381118)"); e != nil {
			return e
		}
		var last bool
		if e := tx.QueryRow(q, `SELECT EXISTS(SELECT 1 FROM staff WHERE id=$1 AND role='manager' AND enabled)
AND NOT EXISTS(SELECT 1 FROM staff WHERE id<>$1 AND role='manager' AND enabled)`, uid).Scan(&last); e != nil {
			return e
		}
		if last {
			return forbidden
		}
		tag, e := tx.Exec(q, "UPDATE staff SET enabled=false WHERE id=$1", uid)
		if e != nil {
			return e
		}
		if tag.RowsAffected() != 1 {
			return bad
		}
		if _, e = tx.Exec(q, "UPDATE support_threads SET assigned=NULL WHERE assigned=$1", uid); e != nil {
			return e
		}
		if _, e = tx.Exec(q, "DELETE FROM support_permissions WHERE staff_id=$1", uid); e != nil {
			return e
		}
		_, e = tx.Exec(q, "DELETE FROM staff_sessions WHERE staff_id=$1", uid)
		return e
	})
	return api.Result{OK: true}, e
}
func (s *Server) staffLogin(q *request) (any, error) {
	var v api.Login
	if q.decode(&v) != nil || email(v.Email) == "" || len(v.Password) > 72 {
		return nil, bad
	}
	if e := s.proof(q, v.Public, ""); e != nil {
		return nil, e
	}
	var r api.StaffAuth
	var hash []byte
	u := &r.Staff
	e := s.DB.QueryRow(q, "SELECT id,email,name,role,enabled,secret FROM staff WHERE email=$1 AND enabled", email(v.Email)).Scan(&u.ID, &u.Email, &u.Name, &u.Role, &u.Enabled, &hash)
	if errors.Is(e, pgx.ErrNoRows) {
		bcrypt.GenerateFromPassword([]byte(v.Password), bcrypt.DefaultCost)
		return nil, unauthorized
	}
	if e != nil {
		return nil, e
	}
	if bcrypt.CompareHashAndPassword(hash, []byte(v.Password)) != nil {
		return nil, unauthorized
	}
	r.Token = id()
	r.Expires = time.Now().Add(2 * time.Hour).Unix()
	e = pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		tag, e := tx.Exec(q, `INSERT INTO staff_sessions(digest,staff_id,public_key,expires)
    SELECT $1,id,$2,$3 FROM staff WHERE id=$4 AND enabled AND secret=$5 FOR SHARE`, api.Hash([]byte(r.Token)), v.Public, r.Expires, u.ID, hash)
		if e != nil {
			return e
		}
		if tag.RowsAffected() != 1 {
			return unauthorized
		}
		_, e = tx.Exec(q, "INSERT INTO audit_events(id,actor,role,action,outcome) VALUES($1,$2,$3,$4,'ok')", id(), u.ID, u.Role, q.r.Pattern)
		return e
	})
	return r, e
}
func (s *Server) staffLogout(q *request) (any, error) {
	_, e := s.DB.Exec(q, "DELETE FROM staff_sessions WHERE digest=$1", q.token)
	return api.Result{OK: true}, e
}
