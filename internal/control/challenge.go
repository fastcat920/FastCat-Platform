package control

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"fastcat.local/platform/api"
	"fmt"
	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"
	"log"
	"time"
)

type VerificationSender interface {
	Send(context.Context, string, any) error
}
type VerificationMessage struct {
	Purpose   string `json:"purpose"`
	Recipient string `json:"recipient"`
	Code      string `json:"code"`
	Expires   int64  `json:"expires"`
}

// Keep the short code out of the database. Bind it to the specific request,
// account, purpose and recipient. A new request invalidates the previous code.
func (s *Server) verificationCode(uid, purpose, to, nonce string) string {
	mac := hmac.New(sha256.New, s.Key.Seed())
	fmt.Fprintf(mac, "fastcat.mail.v1\x00%s\x00%s\x00%s\x00%s", uid, purpose, to, nonce)
	return fmt.Sprintf("%06d", binary.BigEndian.Uint64(mac.Sum(nil))%1000000)
}
func allowCode(q *request, tx pgx.Tx, key string, now int64) error {
	tag, e := tx.Exec(q, `INSERT INTO verification_limits AS v(digest,last_sent,window_start,sends) VALUES($1,$2,$2,1)
 ON CONFLICT(digest) DO UPDATE SET last_sent=$2,window_start=CASE WHEN v.window_start<=$2-3600 THEN $2 ELSE v.window_start END,
 sends=CASE WHEN v.window_start<=$2-3600 THEN 1 ELSE v.sends+1 END
 WHERE v.last_sent<=$2-60 AND (v.sends<5 OR v.window_start<=$2-3600)`, api.Hash([]byte(key)), now)
	if e == nil && tag.RowsAffected() == 0 {
		return api.Error{Code: "retry_later"}
	}
	return e
}
func (s *Server) requestChallenge(q *request) (any, error) {
	var v api.IdentityRequest
	if q.decode(&v) != nil || email(v.Email) == "" || len(v.Password) > 72 {
		return nil, bad
	}
	if !s.mailEnabled(q, s.DB) {
		return nil, api.Error{Code: "mail_disabled"}
	}
	if !s.throttle(q.r, "verification", 10) {
		return nil, api.Error{Code: "retry_later"}
	}
	now := time.Now().Unix()
	to := email(v.Email)
	purpose := "reset"
	uid := q.account
	if uid != "" {
		purpose = "email"
	}
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if uid == "" {
			e := tx.QueryRow(q, "SELECT id FROM accounts WHERE email=$1 AND NOT suspended FOR UPDATE", to).Scan(&uid)
			if errors.Is(e, pgx.ErrNoRows) {
				return nil
			}
			if e != nil {
				return e
			}
		} else {
			var hash []byte
			var old string
			var rekey bool
			if e := tx.QueryRow(q, "SELECT secret,email,rekey FROM accounts WHERE id=$1 AND NOT suspended FOR UPDATE", uid).Scan(&hash, &old, &rekey); e != nil {
				return e
			}
			if _, ok := s.FCBoard.checkPassword(uid, hash, v.Password, rekey); !ok {
				return api.Error{Code: "wrong_password"}
			}
			if old == to {
				return bad
			}
			var taken bool
			if e := tx.QueryRow(q, "SELECT EXISTS(SELECT 1 FROM accounts WHERE email=$1)", to).Scan(&taken); e != nil {
				return e
			}
			if taken {
				return conflict
			}
		}
		if e := allowCode(q, tx, purpose+"/user/"+uid, now); e != nil {
			return e
		}
		if e := allowCode(q, tx, purpose+"/to/"+to, now); e != nil {
			return e
		}
		_, e := tx.Exec(q, `INSERT INTO identity_challenges(account_id,purpose,recipient,nonce,issued,expires,due)
 VALUES($1,$2,$3,$4,$5,$5::bigint+600,$5)
 ON CONFLICT(account_id,purpose) DO UPDATE SET recipient=$3,nonce=$4,issued=$5,expires=excluded.expires,due=$5,
 attempts=0,deliveries=0,delivered=false`, uid, purpose, to, id(), now)
		return e
	})
	// Do not disclose whether an anonymous account was found or recently mailed.
	if purpose == "reset" && errors.Is(err, api.Error{Code: "retry_later"}) {
		err = nil
	}
	return api.Result{OK: true}, err
}
func (s *Server) completeChallenge(q *request) (any, error) {
	var v api.IdentityProof
	if q.decode(&v) != nil || email(v.Email) == "" || len(v.Code) != 6 || len(v.Password) > 72 {
		return nil, bad
	}
	if q.account == "" && len(v.Password) < 10 {
		return nil, bad
	}
	invalid := api.Error{Code: "invalid_code"}
	to := email(v.Email)
	purpose := "reset"
	uid := q.account
	if uid != "" {
		purpose = "email"
	}
	var rejected bool
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		var hash []byte
		var rekey bool
		var e error
		if uid == "" {
			e = tx.QueryRow(q, "SELECT id,secret FROM accounts WHERE email=$1 AND NOT suspended FOR UPDATE", to).Scan(&uid, &hash)
		} else {
			e = tx.QueryRow(q, "SELECT secret,rekey FROM accounts WHERE id=$1 AND NOT suspended FOR UPDATE", uid).Scan(&hash, &rekey)
		}
		if errors.Is(e, pgx.ErrNoRows) {
			return invalid
		}
		if e != nil {
			return e
		}
		var nonce string
		e = tx.QueryRow(q, `UPDATE identity_challenges SET attempts=attempts+1 WHERE account_id=$1 AND purpose=$2 AND recipient=$3
 AND attempts<5 AND expires>$4 AND delivered RETURNING nonce`, uid, purpose, to, time.Now().Unix()).Scan(&nonce)
		if errors.Is(e, pgx.ErrNoRows) {
			return invalid
		}
		if e != nil {
			return e
		}
		if subtle.ConstantTimeCompare([]byte(s.verificationCode(uid, purpose, to, nonce)), []byte(v.Code)) != 1 {
			rejected = true
			return nil // commit failed-attempt counter
		}
		if purpose == "email" {
			if _, ok := s.FCBoard.checkPassword(uid, hash, v.Password, rekey); !ok {
				return api.Error{Code: "wrong_password"}
			}
			// Rehash to defeat a simultaneous login using the old address and hash.
		}
		cost, _ := bcrypt.Cost(hash)
		next, e := bcrypt.GenerateFromPassword([]byte(v.Password), max(cost, bcrypt.DefaultCost))
		if e != nil {
			return e
		}
		if _, e = tx.Exec(q, `UPDATE accounts SET email=$1,secret=$2,rekey=false,management_revision=management_revision+1 WHERE id=$3`, to, next, uid); e != nil {
			return e
		}
		return invalidateIdentity(q, tx, uid)
	})
	if err == nil && rejected {
		err = invalid
	}
	return api.Result{OK: true}, err
}

// Workers claim a timed lease. A retry uses the same key and short code.
// A stale delivery can never activate a superseded request.
func (s *Server) DispatchVerification(ctx context.Context) (bool, error) {
	if !s.mailEnabled(ctx, s.DB) {
		return false, nil
	}
	var nonce, uid string
	var m VerificationMessage
	now := time.Now().Unix()
	e := s.DB.QueryRow(ctx, `UPDATE identity_challenges SET deliveries=deliveries+1,due=$1::bigint+30
 WHERE nonce=(SELECT nonce FROM identity_challenges WHERE NOT delivered AND deliveries<4 AND due<=$1 AND expires>$1
 ORDER BY due,issued LIMIT 1 FOR UPDATE SKIP LOCKED) RETURNING nonce,account_id,purpose,recipient,expires`, now).Scan(&nonce, &uid, &m.Purpose, &m.Recipient, &m.Expires)
	if errors.Is(e, pgx.ErrNoRows) {
		return false, nil
	}
	if e != nil {
		return false, e
	}
	m.Code = s.verificationCode(uid, m.Purpose, m.Recipient, nonce)
	if err := s.sendMail(ctx, api.Hash([]byte(nonce)), m); err != nil {
		return true, err
	}
	_, e = s.DB.Exec(ctx, "UPDATE identity_challenges SET delivered=true WHERE nonce=$1", nonce)
	return true, e
}
func (s *Server) RunMail(ctx context.Context) {
	go func() {
		var next time.Time
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case t := <-ticker.C:
				if !t.Before(next) {
					next = t.Add(time.Minute)
					if err := s.TrackJob(ctx, "邮件提醒", 60, func() error { return s.queueReminders(ctx) }); err != nil && ctx.Err() == nil {
						log.Printf("mail reminders deferred (%T)", err)
					}
					_, _ = s.DB.Exec(ctx, "DELETE FROM member_messages WHERE created<now()-interval '1 day'")
				}
				if e := s.dispatchMemberMessage(ctx); e != nil && ctx.Err() == nil {
					log.Printf("member notification deferred (%T)", e)
				}
			}
		}
	}()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		if more, e := s.DispatchVerification(ctx); e == nil && more {
			continue
		} else if e != nil && ctx.Err() == nil {
			log.Printf("verification delivery deferred (%T)", e)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
