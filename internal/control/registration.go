package control

import (
	"context"
	"crypto/subtle"
	"errors"
	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"
	"net/http"
	"strings"
	"time"
)

type signupPolicy struct {
	Revision int64  `json:"revision"`
	Enabled  bool   `json:"enabled"`
	Invite   bool   `json:"invite"`
	Verify   bool   `json:"verify"`
	Plan     string `json:"plan"`
	Days     int    `json:"days"`
	Mail     bool   `json:"mail"`
}

func (s *Server) readSignup(ctx context.Context, db interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}) (signupPolicy, error) {
	c := signupPolicy{Mail: s.Mailer != nil}
	err := db.QueryRow(ctx, "SELECT revision,enabled,invite,verify,coalesce(plan,''),days FROM registration_settings WHERE singleton").Scan(&c.Revision, &c.Enabled, &c.Invite, &c.Verify, &c.Plan, &c.Days)
	if errors.Is(err, pgx.ErrNoRows) {
		c.Enabled = s.SignupPlan != ""
		return c, nil
	}
	return c, err
}
func (s *Server) registration(q *request) (any, error) {
	if q.r.Method == http.MethodGet {
		return s.readSignup(q, s.DB)
	}
	var c signupPolicy
	if q.decode(&c) != nil || c.Revision < 0 || c.Days < 0 || c.Days > 3650 || (c.Plan == "") != (c.Days == 0) || c.Plan != "" && !shortName.MatchString(c.Plan) {
		return nil, bad
	}
	if c.Enabled && c.Verify && s.Mailer == nil {
		return nil, api.Error{Code: "mail_disabled"}
	}
	tag, e := s.DB.Exec(q, `INSERT INTO registration_settings AS r (revision,enabled,invite,verify,plan,days)
 SELECT $1::bigint+1,$2,$3,$4,NULLIF($5,''),$6 WHERE ($1=0 OR EXISTS(SELECT 1 FROM registration_settings WHERE revision=$1)) AND ($5='' OR EXISTS(SELECT 1 FROM plans WHERE id=$5))
 ON CONFLICT(singleton) DO UPDATE SET revision=excluded.revision,enabled=$2,invite=$3,verify=$4,plan=excluded.plan,days=$6 WHERE r.revision=$1`, c.Revision, c.Enabled, c.Invite, c.Verify, c.Plan, c.Days)
	if e == nil && tag.RowsAffected() != 1 {
		return nil, conflict
	}
	return api.Result{OK: true}, e
}
func (s *Server) signupCode(q *request) (any, error) {
	var v struct {
		Email string `json:"email"`
	}
	if q.decode(&v) != nil || email(v.Email) == "" {
		return nil, bad
	}
	c, e := s.readSignup(q, s.DB)
	if e != nil {
		return nil, e
	}
	if !c.Enabled || !c.Verify {
		return nil, forbidden
	}
	if !c.Mail {
		return nil, api.Error{Code: "mail_disabled"}
	}
	if !s.throttle(q.r, "verification", 10) {
		return nil, api.Error{Code: "retry_later"}
	}
	to, nonce, now := email(v.Email), id(), time.Now().Unix()
	e = pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if e := allowCode(q, tx, "signup:"+to, now); e != nil {
			return e
		}
		_, e := tx.Exec(q, `INSERT INTO registration_codes(email,nonce,expires) VALUES($1,$2,$3) ON CONFLICT(email) DO UPDATE SET nonce=$2,expires=$3,attempts=0`, to, nonce, now+600)
		return e
	})
	if e != nil {
		return nil, e
	}
	e = s.Mailer.Send(q, api.Hash([]byte(nonce)), VerificationMessage{Purpose: "register", Recipient: to, Code: s.verificationCode("", "register", to, nonce), Expires: now + 600})
	if e != nil {
		_, _ = s.DB.Exec(q, "DELETE FROM registration_codes WHERE email=$1 AND nonce=$2", to, nonce)
		return nil, api.Error{Code: "mail_disabled"}
	}
	return api.Result{OK: true}, nil
}
func (s *Server) signup(q *request) (any, error) {
	var v api.Signup
	if q.decode(&v) != nil || email(v.Email) == "" || len(v.Password) < 10 || len(v.Password) > 72 || len(v.Invite) > 48 {
		return nil, bad
	}
	to, invite := email(v.Email), strings.ToLower(strings.TrimSpace(v.Invite))
	c, e := s.readSignup(q, s.DB)
	if e != nil {
		return nil, e
	}
	if !c.Enabled {
		return nil, forbidden
	}
	if c.Invite && invite == "" {
		return nil, api.Error{Code: "invalid_invite"}
	}
	var nonce string
	if c.Verify {
		if !c.Mail {
			return nil, api.Error{Code: "mail_disabled"}
		}
		e = s.DB.QueryRow(q, "UPDATE registration_codes SET attempts=attempts+1 WHERE email=$1 AND expires>$2 AND attempts<5 RETURNING nonce", to, time.Now().Unix()).Scan(&nonce)
		if e != nil || subtle.ConstantTimeCompare([]byte(v.Code), []byte(s.verificationCode("", "register", to, nonce))) != 1 {
			return nil, api.Error{Code: "invalid_code"}
		}
	}
	h, e := bcrypt.GenerateFromPassword([]byte(v.Password), bcrypt.DefaultCost)
	if e != nil {
		return nil, e
	}
	e = pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		current, e := s.readSignup(q, tx)
		if e != nil {
			return e
		}
		if current != c {
			return conflict
		}
		now := time.Now().Unix()
		if c.Verify {
			tag, e := tx.Exec(q, "DELETE FROM registration_codes WHERE email=$1 AND nonce=$2 AND expires>$3", to, nonce, now)
			if e != nil {
				return e
			}
			if tag.RowsAffected() != 1 {
				return api.Error{Code: "invalid_code"}
			}
		}
		plan := c.Plan
		var expiry, reset int64
		if c.Revision == 0 {
			plan = s.SignupPlan
		}
		if plan == "" {
			plan = "未开通"
			if _, e := tx.Exec(q, "INSERT INTO plans(id,name,device_limit,quota) VALUES($1,$1,3,1) ON CONFLICT DO NOTHING", plan); e != nil {
				return e
			}
		} else if c.Days > 0 {
			expiry = now + int64(c.Days)*86400
			reset = min(expiry, shift(now, 1))
		}
		tag, e := tx.Exec(q, `INSERT INTO accounts(id,email,secret,plan_id,expires,inviter,invite_code,reset_at)
 SELECT $1,$2,$3,$4,$7,(SELECT id FROM accounts WHERE invite_code=$5 AND NOT suspended AND closed_at=0),$6,$8
 WHERE $5='' OR EXISTS(SELECT 1 FROM accounts WHERE invite_code=$5 AND NOT suspended AND closed_at=0)`, id(), to, h, plan, invite, id()[:12], expiry, reset)
		if e == nil && tag.RowsAffected() != 1 {
			return api.Error{Code: "invalid_invite"}
		}
		return e
	})
	return api.Result{OK: true}, e
}
