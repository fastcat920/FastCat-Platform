package control

import (
	"errors"
	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"
	"net"
	"net/mail"
	"strconv"
	"strings"
	"time"
)

func email(v string) string {
	v = strings.ToLower(strings.TrimSpace(v))
	a, e := mail.ParseAddress(v)
	if e != nil || a.Address != v || len(v) > 254 {
		return ""
	}
	return v
}
func (s *Server) plan(q *request) (any, error) {
	var p api.Plan
	if q.decode(&p) != nil || !shortName.MatchString(p.ID) || strings.TrimSpace(p.Name) == "" || len(p.Name) > 160 || p.Quota <= 0 || p.Devices < 1 || p.Devices > 200 {
		return nil, bad
	}
	_, e := s.DB.Exec(q, "INSERT INTO plans(id,name,device_limit,quota) VALUES($1,$2,$3,$4)", p.ID, p.Name, p.Devices, p.Quota)
	return p, e
}
func (s *Server) account(q *request) (any, error) {
	var a api.NewAccount
	if q.decode(&a) != nil || email(a.Email) == "" || !shortName.MatchString(a.Plan) || len(a.Password) < 10 || len(a.Password) > 72 || a.Expires <= time.Now().Unix() {
		return nil, bad
	}
	hash, e := bcrypt.GenerateFromPassword([]byte(a.Password), bcrypt.DefaultCost)
	if e != nil {
		return nil, e
	}
	uid := id()
	_, e = s.DB.Exec(q, "INSERT INTO accounts(id,email,secret,plan_id,expires,registered_at) VALUES($1,$2,$3,$4,$5,extract(epoch FROM now())::bigint)", uid, email(a.Email), hash, a.Plan, a.Expires)
	return map[string]string{"id": uid}, e
}
func (s *Server) agent(q *request) (any, error) {
	var a api.Agent
	if q.decode(&a) != nil || !shortName.MatchString(a.ID) || a.Secret != "" {
		return nil, bad
	}
	a.Secret = id()
	_, e := s.DB.Exec(q, "INSERT INTO agents(id,secret_hash) VALUES($1,$2)", a.ID, api.Hash([]byte(a.Secret)))
	return a, e
}
func (s *Server) line(q *request) (any, error) {
	var v api.Provision
	if q.decode(&v) != nil {
		return nil, bad
	}
	l := v.Line
	h, p, e := net.SplitHostPort(l.Address)
	n, err := strconv.ParseUint(p, 10, 16)
	if e != nil || h == "" || len(h) > 253 || err != nil || n == 0 || !shortName.MatchString(l.ID) || len(l.Name) > 160 || l.Name == "" || l.ServerName == "" || len(l.ServerName) > 253 {
		return nil, bad
	}
	e = pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if e := lockPlan(q, tx); e != nil {
			return e
		}
		var scope string
		if err := tx.QueryRow(q, "SELECT scope FROM agents WHERE id=$1 AND enabled AND NOT EXISTS(SELECT 1 FROM machine_services WHERE agent_id=$1) FOR SHARE", v.Agent).Scan(&scope); err != nil {
			return err
		}
		if scope != "" && (scope != "exit" || l.ServerName != api.AgentName(v.Agent, scope)) {
			return bad
		}
		tag, err := tx.Exec(q, `INSERT INTO lines(id,name,address,server_name,agent_id) VALUES($1,$2,$3,$4,$5)
    ON CONFLICT(id) DO UPDATE SET name=EXCLUDED.name WHERE lines.retired_at IS NULL AND lines.agent_id=EXCLUDED.agent_id
    AND lines.address=EXCLUDED.address AND lines.server_name=EXCLUDED.server_name AND lines.name=EXCLUDED.name`, l.ID, l.Name, l.Address, l.ServerName, v.Agent)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return conflict
		}
		attached, err := tx.Exec(q, "INSERT INTO plan_lines(plan_id,line_id) VALUES ($1,$2) ON CONFLICT DO NOTHING", v.Plan, l.ID)
		if err == nil && attached.RowsAffected() != 0 {
			_, err = tx.Exec(q, "UPDATE lines SET revision=revision+1 WHERE id=$1", l.ID)
		}
		return err
	})
	return l, e
}

func (s *Server) login(q *request) (any, error) {
	var v api.Login
	if q.decode(&v) != nil || email(v.Email) == "" || len(v.Password) > 72 || len(v.Name) > 120 || strings.TrimSpace(v.Name) == "" {
		return nil, bad
	}
	if e := s.proof(q, v.Public, ""); e != nil {
		return nil, e
	}
	var uid string
	var hash []byte
	var rekey bool
	e := s.DB.QueryRow(q, "SELECT id,secret,rekey FROM accounts WHERE email=$1 AND NOT suspended", email(v.Email)).Scan(&uid, &hash, &rekey)
	if errors.Is(e, pgx.ErrNoRows) {
		// Use the same cost on missing users to limit account enumeration.
		bcrypt.GenerateFromPassword([]byte(v.Password), bcrypt.DefaultCost)
		return nil, unauthorized
	}
	if e != nil {
		return nil, e
	}
	if bcrypt.CompareHashAndPassword(hash, []byte(v.Password)) != nil {
		return nil, unauthorized
	}
	// Replace a validated imported hash once without weakening a higher cost.
	if rekey {
		cost, e := bcrypt.Cost(hash)
		if e != nil {
			return nil, unauthorized
		}
		fresh, e := bcrypt.GenerateFromPassword([]byte(v.Password), max(cost, bcrypt.DefaultCost))
		if e != nil {
			return nil, e
		}
		tag, e := s.DB.Exec(q, "UPDATE accounts SET secret=$3,rekey=false WHERE id=$1 AND secret=$2 AND rekey AND NOT suspended", uid, hash, fresh)
		if e != nil {
			return nil, e
		}
		if tag.RowsAffected() == 0 {
			if e = s.DB.QueryRow(q, "SELECT secret FROM accounts WHERE id=$1 AND NOT suspended AND NOT rekey", uid).Scan(&fresh); e != nil {
				return nil, e
			}
			if bcrypt.CompareHashAndPassword(fresh, []byte(v.Password)) != nil {
				return nil, unauthorized
			}
		}
		hash = fresh
	}
	if q.r.URL.Path == "/v1/auth/web" {
		return s.webSession(q, uid, hash, v.Public)
	}
	return s.enroll(q, uid, hash, v.Name, v.Public)
}

// Serialize registrations for the account even across multiple API replicas.
func (s *Server) enroll(q *request, uid string, hash []byte, name string, pub []byte) (api.Session, error) {
	var session api.Session
	e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		return enrollLocked(q, tx, uid, hash, name, pub, &session)
	})
	return session, e
}
func enrollLocked(q *request, tx pgx.Tx, uid string, hash []byte, name string, pub []byte, session *api.Session) error {
	var slots, occupied int
	if e := tx.QueryRow(q, `SELECT p.device_limit FROM accounts a JOIN plans p ON a.plan_id=p.id
     WHERE a.id=$1 AND a.secret=$2 AND NOT a.suspended FOR UPDATE OF a`, uid, hash).Scan(&slots); e != nil {
		return e
	}
	err := tx.QueryRow(q, "SELECT id FROM devices WHERE account_id=$1 AND public_key=$2 AND NOT revoked FOR UPDATE", uid, pub).Scan(&session.Device)
	if errors.Is(err, pgx.ErrNoRows) {
		if e := tx.QueryRow(q, "SELECT count(*) FROM devices WHERE account_id=$1 AND NOT revoked", uid).Scan(&occupied); e != nil {
			return e
		}
		// A pending downgrade must not gain more devices before payment.
		var limit int
		if e := tx.QueryRow(q, `SELECT coalesce(min(p.device_limit),$2::int) FROM orders o JOIN plans p ON p.id=o.quote->>'plan'
         WHERE o.account_id=$1 AND o.status='pending' AND o.quote->>'action'='purchase' AND o.expires>$3`, uid, slots, time.Now().Unix()).Scan(&limit); e != nil {
			return e
		}
		if occupied >= min(slots, limit) {
			return api.Error{Code: "device_limit"}
		}
		session.Device = id()
		if _, e := tx.Exec(q, "INSERT INTO devices(id,account_id,name,public_key) VALUES($1,$2,$3,$4)", session.Device, uid, name, pub); e != nil {
			return e
		}
	} else if err != nil {
		return err
	} else {
		if _, e := tx.Exec(q, "UPDATE sessions SET revoked=true WHERE device_id=$1 AND NOT revoked", session.Device); e != nil {
			return e
		}
		if _, e := tx.Exec(q, "UPDATE devices SET name=$1 WHERE id=$2", name, session.Device); e != nil {
			return e
		}
	}
	if _, err = tx.Exec(q, "UPDATE devices SET platform=coalesce(nullif($2,''),platform),last_seen=$3 WHERE id=$1", session.Device, reportedPlatform(q), time.Now().Unix()); err != nil {
		return err
	}
	session.Token = id()
	session.Expires = time.Now().Add(30 * 24 * time.Hour).Unix()
	_, err = tx.Exec(q, "INSERT INTO sessions(digest,device_id,expires) VALUES($1,$2,$3)", api.Hash([]byte(session.Token)), session.Device, session.Expires)
	return err
}
func (s *Server) logout(q *request) (any, error) {
	if q.device == "" {
		_, e := s.DB.Exec(q, "DELETE FROM web_sessions WHERE digest=$1", q.token)
		return api.Result{OK: true}, e
	}
	_, e := s.DB.Exec(q, "UPDATE sessions SET revoked=true WHERE digest=$1", q.token)
	return api.Result{OK: true}, e
}
func (s *Server) profile(q *request) (any, error) {
	var a api.Account
	e := s.DB.QueryRow(q, `SELECT a.id,a.email,a.plan_id,a.expires,a.used,(p.quota+a.bonus_bytes),p.device_limit,a.period,a.reset_at,p.name,coalesce(translate(encode(a.avatar,'base64'),chr(10),''),'') FROM accounts a JOIN plans p ON p.id=a.plan_id WHERE a.id=$1`, q.account).Scan(&a.ID, &a.Email, &a.Plan, &a.Expires, &a.Used, &a.Quota, &a.Devices, &a.Period, &a.ResetAt, &a.PlanName, &a.Avatar)
	return a, e
}
func (s *Server) devices(q *request) (any, error) {
	// A registered device keeps its slot after sign-out. Only show version
	// metadata from the same session, never a previous installation.
	rows, e := s.DB.Query(q, `SELECT d.id,d.name,d.id=$1 AS current_device,
 coalesce(nullif(d.platform,''),a.platform,''),greatest(d.last_seen,a.last_seen) AS activity,
 CASE WHEN s.digest IS NULL OR s.revoked THEN 'signed_out' WHEN s.expires<=$3 THEN 'expired' ELSE 'active' END AS session_state,
 coalesce(a.version,''),coalesce(a.build,0)
 FROM devices d
 LEFT JOIN LATERAL (SELECT digest,revoked,expires FROM sessions WHERE device_id=d.id
  ORDER BY revoked,expires DESC LIMIT 1) s ON true
 LEFT JOIN announcement_devices a ON a.device_id=d.id AND a.session_digest=s.digest
 WHERE d.account_id=$2 AND NOT d.revoked
 ORDER BY current_device DESC, (NOT coalesce(s.revoked,true) AND s.expires>$3) DESC, activity DESC,d.id`, q.device, q.account, time.Now().Unix())
	if e != nil {
		return nil, e
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[api.Device])
}
func (s *Server) revoke(q *request) (any, error) {
	target := q.r.PathValue("id")
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if _, e := tx.Exec(q, "SELECT 1 FROM accounts WHERE id=$1 FOR UPDATE", q.account); e != nil {
			return e
		}
		return revokeRegistration(q, tx, q.account, target)
	})
	return api.Result{OK: true}, err
}

func revokeRegistration(q *request, tx pgx.Tx, uid, device string) error {
	tag, e := tx.Exec(q, "UPDATE devices SET revoked=true WHERE id=$1 AND account_id=$2 AND NOT revoked", device, uid)
	if e != nil {
		return e
	}
	if tag.RowsAffected() != 1 {
		return forbidden
	}
	if _, e = tx.Exec(q, "DELETE FROM support_permissions WHERE session_digest IN (SELECT digest FROM sessions WHERE device_id=$1)", device); e != nil {
		return e
	}
	_, e = tx.Exec(q, "UPDATE sessions SET revoked=true WHERE device_id=$1", device)
	return e
}

// Self-reported display information never participates in device identity or access.
func reportedPlatform(q *request) string {
	switch v := q.r.Header.Get("X-FCP-Platform"); v {
	case "android", "ios", "macos", "tvos", "windows", "linux":
		return v
	}
	return ""
}
