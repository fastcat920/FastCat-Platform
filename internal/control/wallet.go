package control

import (
	"errors"
	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/pricing"
	"github.com/jackc/pgx/v5"
	"strings"
	"time"
)

func move(q *request, tx pgx.Tx, uid, pocket string, change int64, event, ref string) error {
	if change == 0 {
		return nil
	}
	if pocket != "balance" && pocket != "commission" {
		return bad
	}
	var after int64
	e := tx.QueryRow(q, "UPDATE accounts SET "+pocket+"="+pocket+"+$1 WHERE id=$2 AND "+pocket+"+$1>=0 RETURNING "+pocket, change, uid).Scan(&after)
	if errors.Is(e, pgx.ErrNoRows) {
		return api.Error{Code: "insufficient_balance"}
	}
	if e != nil {
		return e
	}
	_, e = tx.Exec(q, "INSERT INTO money_ledger(account_id,pocket,delta,after_value,event,reference,created) VALUES($1,$2,$3,$4,$5,$6,$7)", uid, pocket, change, after, event, ref, time.Now().Unix())
	return e
}
func recordOnce(q *request, tx pgx.Tx, action, key string, value any) (bool, error) {
	hash := digest(value)
	tag, e := tx.Exec(q, "INSERT INTO account_actions VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING", q.account, action, key, hash, time.Now().Unix())
	if e != nil || tag.RowsAffected() == 1 {
		return false, e
	}
	var same bool
	e = tx.QueryRow(q, "SELECT request_hash=$4 FROM account_actions WHERE account_id=$1 AND action=$2 AND op_key=$3", q.account, action, key, hash).Scan(&same)
	if e != nil {
		return false, e
	}
	if !same {
		return false, conflict
	}
	return true, nil
}
func (s *Server) wallet(q *request) (any, error) {
	var v api.Wallet
	e := s.DB.QueryRow(q, `SELECT a.balance,a.commission,a.invite_code,
 (SELECT count(*) FROM accounts c WHERE c.inviter=a.id),
 (SELECT count(*) FROM accounts c WHERE c.inviter=a.id AND EXISTS (SELECT 1 FROM orders o WHERE o.account_id=c.id AND o.status='paid' AND o.quote->>'action'='purchase')),
 a.member_bp,a.referral_bp FROM accounts a WHERE a.id=$1`, q.account).Scan(&v.Balance, &v.Commission, &v.Code, &v.Invited, &v.Valid, &v.MemberBP, &v.ReferralBP)
	return v, e
}
func (s *Server) ledger(q *request) (any, error) {
	rows, e := s.DB.Query(q, "SELECT pocket,delta,after_value,event,reference,created FROM money_ledger WHERE account_id=$1 ORDER BY seq DESC LIMIT 200", q.account)
	if e != nil {
		return nil, e
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[api.Entry])
}
func (s *Server) issueGift(q *request) (any, error) {
	var v api.Gift
	if q.decode(&v) != nil || v.Code != "" || v.Amount < 1 || v.Amount > pricing.MaxAmount || v.Until <= time.Now().Unix() {
		return nil, bad
	}
	v.Code = id()
	_, e := s.DB.Exec(q, "INSERT INTO gifts(hash,amount,expires) VALUES($1,$2,$3)", api.Hash([]byte(v.Code)), v.Amount, v.Until)
	return v, e
}
func (s *Server) redeemGift(q *request) (any, error) {
	var v api.Code
	if q.decode(&v) != nil || len(v.Code) != 48 {
		return nil, bad
	}
	e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if err := lockAccount(q, tx, q.account); err != nil {
			return err
		}
		hash := api.Hash([]byte(v.Code))
		var amount int64
		var owner string
		err := tx.QueryRow(q, "SELECT amount,COALESCE(owner,'') FROM gifts WHERE hash=$1 AND expires>$2 FOR UPDATE", hash, time.Now().Unix()).Scan(&amount, &owner)
		if errors.Is(err, pgx.ErrNoRows) {
			return pricing.Unavailable
		}
		if err != nil {
			return err
		}
		if owner == q.account {
			return nil
		}
		if owner != "" {
			return pricing.Unavailable
		}
		if _, err = tx.Exec(q, "UPDATE gifts SET owner=$1 WHERE hash=$2", q.account, hash); err != nil {
			return err
		}
		return move(q, tx, q.account, "balance", amount, "gift", hash)
	})
	return api.Result{OK: true}, e
}
func (s *Server) transfer(q *request) (any, error) {
	var v api.Movement
	if q.decode(&v) != nil || !shortName.MatchString(v.Key) || v.Amount < 1 || v.Amount > pricing.MaxAmount || v.Method != "" || v.Destination != "" {
		return nil, bad
	}
	e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if e := lockAccount(q, tx, q.account); e != nil {
			return e
		}
		done, e := recordOnce(q, tx, "transfer", v.Key, v)
		if done || e != nil {
			return e
		}
		if e = move(q, tx, q.account, "commission", -v.Amount, "transfer", v.Key); e != nil {
			return e
		}
		return move(q, tx, q.account, "balance", v.Amount, "transfer", v.Key)
	})
	return api.Result{OK: true}, e
}
func (s *Server) withdraw(q *request) (any, error) {
	var v api.Movement
	if q.decode(&v) != nil || !shortName.MatchString(v.Key) || v.Amount < 1 || v.Amount > pricing.MaxAmount || v.Method != "manual" || strings.TrimSpace(v.Destination) == "" || len(v.Destination) > 200 {
		return nil, bad
	}
	e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if e := lockAccount(q, tx, q.account); e != nil {
			return e
		}
		done, e := recordOnce(q, tx, "withdraw", v.Key, v)
		if done || e != nil {
			return e
		}
		oid := id()
		if e = move(q, tx, q.account, "commission", -v.Amount, "withdraw", oid); e != nil {
			return e
		}
		_, e = tx.Exec(q, `INSERT INTO withdrawals VALUES($1,$2,$3,$4,$5,$6,$7,'requested',$8)`, oid, q.account, v.Key, digest(v), v.Amount, v.Method, v.Destination, time.Now().Unix())
		return e
	})
	return api.Result{OK: true}, e
}
func (s *Server) withdrawalList(q *request) (any, error) {
	rows, e := s.DB.Query(q, "SELECT id,amount,method,status,created FROM withdrawals WHERE ($1='' OR account_id=$1) ORDER BY created DESC LIMIT 100", q.account)
	if e != nil {
		return nil, e
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[api.Withdrawal])
}
func (s *Server) decide(q *request) (any, error) {
	var d api.Decision
	if q.decode(&d) != nil {
		return nil, bad
	}
	state := "declined"
	if d.Approve {
		state = "approved"
	}
	e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		var uid, old string
		var amount int64
		oid := q.r.PathValue("id")
		if e := tx.QueryRow(q, "SELECT account_id,amount,status FROM withdrawals WHERE id=$1 FOR UPDATE", oid).Scan(&uid, &amount, &old); e != nil {
			return e
		}
		if old == state {
			return nil
		}
		if old != "requested" {
			return conflict
		}
		if !d.Approve {
			if e := move(q, tx, uid, "commission", amount, "withdrawal_return", oid); e != nil {
				return e
			}
		}
		_, e := tx.Exec(q, "UPDATE withdrawals SET status=$2 WHERE id=$1", oid, state)
		return e
	})
	return api.Result{OK: true}, e
}
