package control

import (
	"bytes"
	"crypto/hmac"
	"crypto/md5" // Verification of already issued FCBoard credentials only.
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"
)

type fcVerifier struct {
	Format string
	Salt   string
	Tag    []byte
}

const fcPasswordPrefix = "fcboard-v1:"

// Weak legacy verifiers are protected with a migration-only server key and
// replaced by a native bcrypt verifier at the first successful password login.
func (b *FCBoardBridge) password(u FCBoardUser, account string) ([]byte, bool) {
	raw := []byte(u.Hash)
	if u.Algo == "" || u.Algo == "bcrypt" {
		cost, e := bcrypt.Cost(raw)
		if e != nil || len(raw) != 60 || cost > 16 || !(strings.HasPrefix(u.Hash, "$2y$") || strings.HasPrefix(u.Hash, "$2b$") || strings.HasPrefix(u.Hash, "$2a$")) {
			return nil, false
		}
		return raw, true
	}
	if u.Algo != "md5" && u.Algo != "md5salt" && u.Algo != "sha256" || len(u.Salt) > 256 {
		return nil, false
	}
	input, err := hex.DecodeString(u.Hash)
	if err != nil || (u.Algo == "sha256" && len(input) != 32) || (u.Algo != "sha256" && len(input) != 16) {
		return nil, false
	}
	payload, err := json.Marshal(fcVerifier{u.Algo, u.Salt, b.tag(account, u.Algo, u.Salt, input)})
	return append([]byte(fcPasswordPrefix), payload...), err == nil
}
func (b *FCBoardBridge) tag(account, algo, salt string, digest []byte) []byte {
	mac := hmac.New(sha256.New, b.Key)
	mac.Write([]byte("fcboard/legacy-password\x00" + account + "\x00" + algo + "\x00" + salt + "\x00"))
	mac.Write(digest)
	return mac.Sum(nil)
}

func (b *FCBoardBridge) checkPassword(uid string, stored []byte, password string, rekey bool) (int, bool) {
	if !bytes.HasPrefix(stored, []byte(fcPasswordPrefix)) {
		cost, e := bcrypt.Cost(stored)
		return cost, e == nil && bcrypt.CompareHashAndPassword(stored, []byte(password)) == nil
	}
	if !rekey || (!b.enabled() && !b.dataOnly()) || password == "" {
		return 0, false
	}
	var v fcVerifier
	if json.Unmarshal(stored[len(fcPasswordPrefix):], &v) != nil {
		return 0, false
	}
	var digest []byte
	switch v.Format {
	case "md5", "md5salt":
		if v.Format == "md5salt" {
			password += v.Salt
		}
		sum := md5.Sum([]byte(password))
		digest = sum[:]
	case "sha256":
		sum := sha256.Sum256([]byte(password))
		digest = sum[:]
	default:
		return 0, false
	}
	if !hmac.Equal(v.Tag, b.tag(uid, v.Format, v.Salt, digest)) {
		// Match the normal login cost, even for historical accounts.
		_, _ = bcrypt.GenerateFromPassword([]byte("migration-login-failed"), bcrypt.DefaultCost)
		return 0, false
	}
	return bcrypt.DefaultCost, true
}

// A lost response may be recovered by the same proof key for five minutes.
// Never mint a second session or store a usable bearer in the receipt table.
func (b *FCBoardBridge) exchangeToken(oldDigest, uid string, public []byte, exchanged int64) string {
	mac := hmac.New(sha256.New, b.Key)
	mac.Write([]byte("fcboard/exchange/v1\x00" + oldDigest + "\x00" + uid + "\x00" + strconv.FormatInt(exchanged, 10) + "\x00"))
	mac.Write(public)
	return hex.EncodeToString(mac.Sum(nil)[:24])
}

// The old account credential is checked only against an authenticated export.
// The client cannot nominate an account or exchange a public subscription URL.
// Consume and enroll in the same transaction, locking the account first.
func (s *Server) fcExchange(q *request) (any, error) {
	var v struct {
		Credential string `json:"credential"`
		Name       string `json:"name"`
		Public     []byte `json:"public_key"`
	}
	if !s.FCBoard.enabled() {
		return nil, unauthorized
	}
	if q.decode(&v) != nil || len(v.Credential) < 32 || len(v.Credential) > 4096 || strings.TrimSpace(v.Name) == "" || len(v.Name) > 120 || strings.ContainsAny(v.Name, "\r\n\t") {
		return nil, bad
	}
	if err := s.proof(q, v.Public, ""); err != nil {
		return nil, err
	}
	digest, gateway := s.FCBoard.legacyDigest(v.Credential)
	if digest == "" {
		return nil, unauthorized
	}
	var session api.Session
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		var uid string
		var hash []byte
		if err := tx.QueryRow(q, `SELECT a.id,a.secret FROM accounts a JOIN fcboard_sessions l ON l.account_id=a.id
    WHERE l.digest=$1 AND l.gateway=$2 AND NOT a.suspended AND a.closed_at=0 FOR UPDATE OF a`, digest, gateway).Scan(&uid, &hash); err != nil {
			return err
		}
		var expires int64
		var oldDevice string
		now := time.Now().Unix()
		if err := tx.QueryRow(q, `UPDATE fcboard_sessions SET exchanged_at=$2,revoked=true WHERE digest=$1
    AND NOT revoked AND expires>$2 AND exchanged_at IS NULL RETURNING expires,device_ref`, digest, now).Scan(&expires, &oldDevice); err != nil {
			if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			var stamp int64
			if e := tx.QueryRow(q, `SELECT exchanged_at FROM fcboard_sessions WHERE digest=$1 AND account_id=$2
              AND exchanged_at BETWEEN $3::bigint-300 AND $3 AND expires>$3 AND revoked`, digest, uid, now).Scan(&stamp); e != nil {
				return e
			}
			session.Token = s.FCBoard.exchangeToken(digest, uid, v.Public, stamp)
			return tx.QueryRow(q, `SELECT s.device_id,s.expires FROM sessions s JOIN devices d ON d.id=s.device_id
             WHERE s.digest=$1 AND d.account_id=$2 AND d.public_key=$3 AND NOT s.revoked AND NOT d.revoked AND s.expires>$4
             FOR SHARE OF d,s`, api.Hash([]byte(session.Token)), uid, v.Public, now).Scan(&session.Device, &session.Expires)
		}
		if gateway {
			// Revoke the old reservation under the account lock before enrollment.
			// Rollback restores the old session on a failed replacement.
			if err := revokeRegistration(q, tx, uid, oldDevice, "account"); err != nil {
				return err
			}
		}
		if err := enrollLocked(q, tx, uid, hash, v.Name, v.Public, &session); err != nil {
			return err
		}
		old := api.Hash([]byte(session.Token))
		session.Token = s.FCBoard.exchangeToken(digest, uid, v.Public, now)
		return tx.QueryRow(q, `UPDATE sessions SET expires=least(expires,$2),digest=$3 WHERE digest=$1 AND NOT revoked RETURNING expires`,
			old, expires, api.Hash([]byte(session.Token))).Scan(&session.Expires)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, unauthorized
	}
	return session, err
}
