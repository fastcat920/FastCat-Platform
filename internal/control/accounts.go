package control

import (
	"context"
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
	if q.decode(&p) != nil || p.ID != "" && !shortName.MatchString(p.ID) || strings.TrimSpace(p.Name) == "" || len(p.Name) > 160 || p.Quota <= 0 || p.Devices < 1 || p.Devices > 200 || p.Bandwidth < 0 || p.Bandwidth > 100000 {
		return nil, bad
	}
	e := s.DB.QueryRow(q, "INSERT INTO plans(id,name,device_limit,quota,bandwidth_mbps) VALUES($1,$2,$3,$4,$5) RETURNING id", p.ID, p.Name, p.Devices, p.Quota, p.Bandwidth).Scan(&p.ID)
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
	_, e = s.DB.Exec(q, "INSERT INTO accounts(id,email,secret,plan_id,expires,registered_at,member_no) VALUES($1,$2,$3,$4,$5,extract(epoch FROM now())::bigint,next_public_member_no())", uid, email(a.Email), hash, a.Plan, a.Expires)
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
	uid, hash, e := s.checkAccountPassword(q, email(v.Email), v.Password, false)
	if e != nil {
		return nil, e
	}
	if q.r.URL.Path == "/v1/auth/web" {
		return s.webSession(q, uid, hash, v.Public)
	}
	return s.enroll(q, uid, hash, v.Name, v.Public)
}

func (s *Server) checkAccountPassword(q context.Context, addr, password string, legacyOnly bool) (string, []byte, error) {
	var uid string
	var hash []byte
	var rekey bool
	stmt := "SELECT id,secret,rekey FROM accounts WHERE email=$1 AND NOT suspended AND closed_at=0"
	if legacyOnly {
		stmt += " AND EXISTS(SELECT FROM fcboard_users WHERE account_id=accounts.id)"
	}
	e := s.DB.QueryRow(q, stmt, addr).Scan(&uid, &hash, &rekey)
	if errors.Is(e, pgx.ErrNoRows) {
		// Use the same cost on missing users to limit account enumeration.
		bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
		return "", nil, unauthorized
	}
	if e != nil {
		return "", nil, e
	}
	cost, ok := s.FCBoard.checkPassword(uid, hash, password, rekey)
	if !ok {
		return "", nil, unauthorized
	}
	// Replace a validated imported hash once without weakening a higher cost.
	if rekey {
		fresh, e := bcrypt.GenerateFromPassword([]byte(password), max(cost, bcrypt.DefaultCost))
		if e != nil {
			return "", nil, e
		}
		tag, e := s.DB.Exec(q, "UPDATE accounts SET secret=$3,rekey=false WHERE id=$1 AND secret=$2 AND rekey AND NOT suspended", uid, hash, fresh)
		if e != nil {
			return "", nil, e
		}
		if tag.RowsAffected() == 0 {
			if e = s.DB.QueryRow(q, "SELECT secret FROM accounts WHERE id=$1 AND NOT suspended AND NOT rekey", uid).Scan(&fresh); e != nil {
				return "", nil, e
			}
			if bcrypt.CompareHashAndPassword(fresh, []byte(password)) != nil {
				return "", nil, unauthorized
			}
		}
		hash = fresh
	}
	return uid, hash, nil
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
	var slots int
	if e := tx.QueryRow(q, `SELECT p.device_limit FROM accounts a JOIN account_plans p ON p.account_id=a.id
     WHERE a.id=$1 AND a.secret=$2 AND NOT a.suspended FOR UPDATE OF a`, uid, hash).Scan(&slots); e != nil {
		return e
	}
	// The account lock serializes both fresh registrations and returns. A
	// matching key only reuses its slot while it has a valid session.
	var active bool
	err := tx.QueryRow(q, `SELECT d.id,EXISTS(SELECT FROM active_devices a WHERE a.id=d.id)
 FROM devices d WHERE account_id=$1 AND public_key=$2
 ORDER BY revoked,last_seen DESC,id LIMIT 1 FOR UPDATE OF d`, uid, pub).Scan(&session.Device, &active)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if !active {
		if e := requireDeviceSlot(q, tx, uid, slots); e != nil {
			return e
		}
	}
	if errors.Is(err, pgx.ErrNoRows) {
		session.Device = id()
		if _, e := tx.Exec(q, "INSERT INTO devices(id,account_id,name,public_key) VALUES($1,$2,$3,$4)", session.Device, uid, name, pub); e != nil {
			return e
		}
	} else {
		if _, e := tx.Exec(q, "UPDATE sessions SET revoked=true WHERE device_id=$1 AND NOT revoked", session.Device); e != nil {
			return e
		}
		if _, e := tx.Exec(q, "UPDATE devices SET name=$1,revoked=false,removed_at=0,removed_by='' WHERE id=$2", name, session.Device); e != nil {
			return e
		}
	}
	if _, err = tx.Exec(q, "UPDATE devices SET platform=coalesce(nullif($2,''),platform),last_seen=$3 WHERE id=$1", session.Device, reportedPlatform(q), time.Now().Unix()); err != nil {
		return err
	}
	session.Token = id()
	session.Expires = time.Now().Add(30 * 24 * time.Hour).Unix()
	_, err = tx.Exec(q, "INSERT INTO sessions(digest,device_id,expires,foreground,presence_at) VALUES($1,$2,$3,true,floor(extract(epoch FROM now()))::bigint)", api.Hash([]byte(session.Token)), session.Device, session.Expires)
	return err
}
func requireDeviceSlot(q context.Context, tx pgx.Tx, uid string, slots int) error {
	var occupied int
	if e := tx.QueryRow(q, "SELECT count(*) FROM active_devices WHERE account_id=$1", uid).Scan(&occupied); e != nil {
		return e
	}
	// A pending downgrade must not gain more devices before payment.
	var limit int
	if e := tx.QueryRow(q, `SELECT coalesce(min(nullif(coalesce(a.custom_devices,CASE WHEN p.id=a.plan_id THEN a.held_devices END,p.device_limit),0)),$2::int) FROM orders o JOIN accounts a ON a.id=o.account_id JOIN plans p ON p.id=o.quote->>'plan'
         WHERE o.account_id=$1 AND o.status='pending' AND o.quote->>'action'='purchase' AND o.expires>$3`, uid, slots, time.Now().Unix()).Scan(&limit); e != nil {
		return e
	}
	// Only a grandfathered legacy subscription may have zero (unlimited)
	// held devices. A pending change to a finite plan still reserves its cap.
	if slots > 0 && occupied >= slots || limit > 0 && occupied >= limit {
		return api.Error{Code: "device_limit"}
	}
	return nil
}

func (s *Server) logout(q *request) (any, error) {
	if q.device == "" {
		_, e := s.DB.Exec(q, "DELETE FROM web_sessions WHERE digest=$1", q.token)
		return api.Result{OK: true}, e
	}
	e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(q, "SELECT 1 FROM accounts WHERE id=$1 FOR UPDATE", q.account); err != nil {
			return err
		}
		// A delayed logout must never revoke a replacement login.
		var current bool
		if err := tx.QueryRow(q, "SELECT EXISTS(SELECT FROM sessions WHERE digest=$1 AND device_id=$2 AND NOT revoked)", q.token, q.device).Scan(&current); err != nil || !current {
			return err
		}
		return revokeRegistration(q, tx, q.account, q.device, "logout")
	})
	return api.Result{OK: true}, e
}
func (s *Server) profile(q *request) (any, error) {
	var a api.Account
	e := s.DB.QueryRow(q, `SELECT a.id,a.email,a.plan_id,a.expires,a.used,(p.quota+a.bonus_bytes),p.device_limit,p.bandwidth_mbps,a.period,a.reset_at,p.name,coalesce((select config->>'name_en' from products where plan_id=p.id),''),coalesce(translate(encode(a.avatar,'base64'),chr(10),''),'') FROM accounts a JOIN account_plans p ON p.account_id=a.id WHERE a.id=$1`, q.account).Scan(&a.ID, &a.Email, &a.Plan, &a.Expires, &a.Used, &a.Quota, &a.Devices, &a.Bandwidth, &a.Period, &a.ResetAt, &a.PlanName, &a.PlanNameEN, &a.Avatar)
	return a, e
}
func (s *Server) devices(q *request) (any, error) {
	return s.listDevices(q, false)
}
func (s *Server) deviceRoster(q *request) (any, error) {
	return s.listDevices(q, true)
}

func (s *Server) listDevices(q *request, history bool) ([]api.Device, error) {
	rows, e := s.DB.Query(q, `SELECT vpn_state,location,location_en,isp,isp_en,located_at,os_version,session_state='active' AND activity>extract(epoch FROM now())-300,
        id,name,id=$1,platform,activity,session_state,version,build,device_state,removed_at,removed_by,last_online
        FROM device_roster WHERE account_id=$2 AND ($3 OR device_state<>'removed')
        ORDER BY id=$1 DESC,device_state='online' DESC,device_state='offline' DESC,
        removed_at DESC,last_online DESC,activity DESC,id`, q.device, q.account, history)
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
		// A delayed self-removal must not disconnect a new login on the same device.
		if q.device != "" {
			var valid bool
			if e := tx.QueryRow(q, "SELECT EXISTS(SELECT FROM sessions WHERE digest=$1 AND device_id=$2 AND NOT revoked AND expires>extract(epoch FROM now()))", q.token, q.device).Scan(&valid); e != nil {
				return e
			}
			if !valid {
				return unauthorized
			}
		}
		return revokeRegistration(q, tx, q.account, target, "member")
	})
	return api.Result{OK: true}, err
}

// An expired device has already released its slot. Preserve that removal
// date if a subsequent account-wide signout also revokes its credentials.
const revokeDeviceFields = `UPDATE devices d SET revoked=true,
 removed_at=least(floor(extract(epoch FROM now()))::bigint,
   coalesce((SELECT max(s.expires) FROM sessions s
     WHERE s.device_id=d.id AND NOT s.revoked AND s.expires>0),d.last_seen))
`
const ownedRegistration = ` WHERE NOT d.revoked AND d.account_id=$1`
const revokeDevicesSQL = revokeDeviceFields + `,removed_by='account'` + ownedRegistration

func revokeRegistration(q context.Context, tx pgx.Tx, uid, device, source string) error {
	tag, e := tx.Exec(q, revokeDeviceFields+`,removed_by=$3`+ownedRegistration+" AND d.id=$2", uid, device, source)
	if e != nil {
		return e
	}
	if tag.RowsAffected() != 1 {
		return forbidden
	}
	if _, e = tx.Exec(q, "DELETE FROM support_permissions WHERE session_digest IN (SELECT digest FROM sessions WHERE device_id=$1)", device); e != nil {
		return e
	}
	_, e = tx.Exec(q, "UPDATE sessions SET revoked=true WHERE device_id=$1 AND NOT revoked", device)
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
