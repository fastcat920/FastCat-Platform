// Package clouddesk hosts the platform's cloud provider adapters. The adapters
// have no database credentials and cannot serve HTTP or start their own sessions.
package clouddesk

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Preserve insertion order in config revisions. jsonb would reorder the user's
// fields. Keep the entire document, including past publications, encrypted.
const Schema = `
CREATE TABLE IF NOT EXISTS cloud_desk (
 singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
 state bytea, revision bigint NOT NULL DEFAULT 0,
 next_check bigint NOT NULL DEFAULT 0
);
INSERT INTO cloud_desk(singleton) VALUES(true) ON CONFLICT DO NOTHING;
CREATE TABLE IF NOT EXISTS cloud_desk_parts (
 owner text NOT NULL, upload text NOT NULL, part integer NOT NULL,
 data bytea NOT NULL, expires bigint NOT NULL, PRIMARY KEY(owner,upload,part)
);
CREATE INDEX IF NOT EXISTS cloud_desk_parts_expiry ON cloud_desk_parts(expires);
`

func derive(secret []byte, purpose string) []byte {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte("fastcat.cloud.v1/" + purpose))
	return mac.Sum(nil)
}

func protector(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

var errProtocol = errors.New("invalid cloud adapter message")
var errState = errors.New("cloud data unavailable")

const maxState = 32 << 20

type stateSession struct {
	db      *pgxpool.Conn
	aead    cipher.AEAD
	tx      pgx.Tx
	discard bool
	locks   map[string]bool
}

// Session locks span cloud requests but never keep a SQL transaction open.
// Checkpoint writes are committed individually before the next provider call.
func (s *stateSession) close() {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if s.tx != nil {
		_ = s.tx.Rollback(ctx)
	}
	if s.discard {
		_ = s.db.Hijack().Close(ctx)
		return
	}
	for key := range s.locks {
		if err := s.unlock(ctx, key); err != nil {
			_ = s.db.Hijack().Close(ctx)
			return
		}
	}
	s.db.Release()
}

func (s *stateSession) unlock(ctx context.Context, key string) error {
	if !s.locks[key] {
		return errProtocol
	}
	var ok bool
	if err := s.db.QueryRow(ctx, "SELECT pg_advisory_unlock(hashtextextended('fcp/desk/' || $1::text,0))", key).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return errProtocol
	}
	delete(s.locks, key)
	return nil
}

func (s *stateSession) read(ctx context.Context, write bool) (json.RawMessage, error) {
	if s.tx != nil {
		return nil, errProtocol
	}
	var data []byte
	var err error
	if write {
		s.tx, err = s.db.Begin(ctx)
		if err != nil {
			return nil, err
		}
		err = s.tx.QueryRow(ctx, "SELECT state FROM cloud_desk WHERE singleton FOR UPDATE").Scan(&data)
	} else {
		err = s.db.QueryRow(ctx, "SELECT state FROM cloud_desk WHERE singleton").Scan(&data)
	}
	if err != nil || data == nil {
		return nil, err
	}
	plain, err := s.aead.Open(nil, nil, data, []byte("cloud_desk/v1"))
	if err != nil || !json.Valid(plain) {
		return nil, errState
	}
	return plain, nil
}

func nextCheck(data json.RawMessage) (int64, error) {
	var task struct {
		Certs []struct {
			Checked int64 `json:"checked_at"`
		} `json:"certificates"`
		Jobs []struct {
			Status  string `json:"status"`
			Next    int64  `json:"next_at"`
			Started int64  `json:"started_at"`
		} `json:"notification_jobs"`
	}
	if err := json.Unmarshal(data, &task); err != nil {
		return 0, err
	}
	var next int64
	schedule := func(n int64) {
		if next == 0 || next > n {
			next = max(1, n)
		}
	}
	for _, c := range task.Certs {
		schedule(c.Checked + 21600)
	}
	for _, j := range task.Jobs {
		switch j.Status {
		case "pending", "retry":
			schedule(j.Next)
		case "sending":
			schedule(j.Started + 121)
		}
	}
	return next, nil
}

func (s *stateSession) exchange(ctx context.Context, op string, v json.RawMessage) (any, error) {
	switch op {
	case "read", "begin":
		return s.read(ctx, op == "begin")
	case "abort", "save":
		if s.tx == nil {
			return nil, errProtocol
		}
		if op == "abort" {
			err := s.tx.Rollback(ctx)
			s.tx = nil
			return true, err
		}
		if len(v) > maxState {
			return nil, &Fault{Status: 413, Message: "云配置及历史记录超过容量上限，请清理无用草稿后重试"}
		}
		next, err := nextCheck(v)
		if err != nil {
			return nil, err
		}
		sealed := s.aead.Seal(nil, nil, v, []byte("cloud_desk/v1"))
		if _, err = s.tx.Exec(ctx, "UPDATE cloud_desk SET state=$1,revision=revision+1,next_check=$2 WHERE singleton", sealed, next); err != nil {
			return nil, err
		}
		err = s.tx.Commit(ctx)
		s.tx = nil
		return true, err
	case "lock", "unlock":
		var name string
		if s.tx != nil || json.Unmarshal(v, &name) != nil || len(name) > 128 || len(name) == 0 {
			return nil, errProtocol
		}
		if op == "unlock" {
			return true, s.unlock(ctx, name)
		}
		if s.locks[name] {
			return nil, errProtocol
		}
		var acquired bool
		err := s.db.QueryRow(ctx, "SELECT pg_try_advisory_lock(hashtextextended('fcp/desk/' || $1::text,0))", name).Scan(&acquired)
		if err != nil {
			s.discard = true
		}
		if err == nil && acquired {
			s.locks[name] = true
		}
		return acquired, err
	}
	return nil, errProtocol
}
