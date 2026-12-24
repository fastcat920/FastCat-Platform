package control

import (
	_ "embed"
	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
)

//go:embed member_rights.sql
var memberRightsSchema string

func (s *Server) memberRights(q *request) (any, error) {
	var v struct {
		Admin    bool  `json:"is_admin"`
		Employee bool  `json:"is_staff"`
		Revision int64 `json:"revision"`
	}
	uid := q.r.PathValue("id")
	if q.decode(&v) != nil || v.Revision < 1 || !shortName.MatchString(uid) {
		return nil, bad
	}
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if _, e := tx.Exec(q, "SELECT pg_advisory_xact_lock(62381118)"); e != nil {
			return e
		}
		if q.staff.ID != "bootstrap" {
			var allowed bool
			if e := tx.QueryRow(q, "SELECT EXISTS(SELECT FROM staff WHERE id=$1 AND enabled AND role='manager')", q.staff.ID).Scan(&allowed); e != nil {
				return e
			}
			if !allowed {
				return forbidden
			}
		}
		var addr string
		var secret []byte
		if e := tx.QueryRow(q, "SELECT email,secret FROM accounts WHERE id=$1 AND management_revision=$2 AND closed_at=0 AND NOT suspended FOR UPDATE", uid, v.Revision).Scan(&addr, &secret); e != nil {
			return conflict
		}
		var sid, oldRole string
		var enabled bool
		e := tx.QueryRow(q, "SELECT id,role,enabled FROM staff WHERE account_id=$1 FOR UPDATE", uid).Scan(&sid, &oldRole, &enabled)
		if e != nil && e != pgx.ErrNoRows {
			return e
		}
		if sid == q.staff.ID && !v.Admin {
			return forbidden
		}
		if enabled && oldRole == "manager" && !v.Admin {
			var other bool
			if e = tx.QueryRow(q, "SELECT EXISTS(SELECT FROM staff WHERE id<>$1 AND enabled AND role='manager')", sid).Scan(&other); e != nil {
				return e
			}
			if !other {
				return forbidden
			}
		}
		role := "support"
		if v.Admin {
			role = "manager"
		}
		active := v.Admin || v.Employee
		if sid == "" {
			if !active {
				return bad
			}
			sid = id()
			_, e = tx.Exec(q, "INSERT INTO staff(id,email,name,secret,account_id,role,employee) VALUES($1,$2,$3,$4,$5,$6,$7)", sid, addr, "成员 "+uid[:min(8, len(uid))], secret, uid, role, v.Employee)
		} else {
			_, e = tx.Exec(q, "UPDATE staff SET role=$2,employee=$3,enabled=$4,extra_roles='{}',pending_review=false,revision=revision+1 WHERE id=$1", sid, role, v.Employee, active)
		}
		if e != nil {
			return e
		}
		if enabled && oldRole == "manager" && !v.Admin {
			if e = cancelUnsent(q, tx, sid); e != nil {
				return e
			}
		}
		if !active {
			if _, e = tx.Exec(q, "UPDATE support_threads SET assigned=NULL WHERE assigned=$1", sid); e != nil {
				return e
			}
			if _, e = tx.Exec(q, "DELETE FROM support_permissions WHERE staff_id=$1", sid); e != nil {
				return e
			}
		}
		if _, e = tx.Exec(q, "DELETE FROM staff_sessions WHERE staff_id=$1", sid); e != nil {
			return e
		}
		if _, e = tx.Exec(q, "UPDATE accounts SET management_revision=management_revision+1 WHERE id=$1", uid); e != nil {
			return e
		}
		_, e = tx.Exec(q, "UPDATE audit_events SET reason='is_admin='||$2::boolean::text||', is_staff='||$3::boolean::text WHERE id=$1", q.auditID, v.Admin, v.Employee)
		return e
	})
	return api.Result{OK: true}, err
}
