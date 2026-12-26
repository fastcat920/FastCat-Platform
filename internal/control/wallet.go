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
	return moveWithCarry(q, tx, uid, pocket, change, 0, event, ref)
}

// carried_balance is the subset of the ordinary balance funded by exchanges,
// new promotional gift cards or transferred commission. Its later use is not another commissionable sale.
func moveWithCarry(q *request, tx pgx.Tx, uid, pocket string, change, carried int64, event, ref string) error {
	if carried != 0 && (pocket != "balance" || carried < min(change, 0) || carried > max(change, 0)) {
		return bad
	}
	if change == 0 {
		return nil
	}
	if pocket != "balance" && pocket != "commission" {
		return bad
	}
	var after int64
	var e error
	if pocket == "balance" {
		e = tx.QueryRow(q, `UPDATE accounts SET balance=balance+$1,carried_balance=carried_balance+$3
 WHERE id=$2 AND carried_balance+$3>=0 AND balance+$1>=carried_balance+$3 RETURNING balance`, change, uid, carried).Scan(&after)
	} else {
		e = tx.QueryRow(q, "UPDATE accounts SET commission=commission+$1 WHERE id=$2 AND commission+$1>=0 RETURNING commission", change, uid).Scan(&after)
	}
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
	var custom bool
	e := s.DB.QueryRow(q, `SELECT a.balance,a.commission,CASE WHEN a.promoter_disabled THEN '' ELSE a.invite_code END,
 (SELECT coalesce(sum(net),0) FROM referral_rewards WHERE payee=a.id AND settled=0),a.commission_debt,a.promoter_disabled,
 CASE WHEN a.referral_override THEN a.all_orders ELSE r.all_orders END,r.options,a.referral_override,
 (SELECT count(*) FROM accounts c WHERE c.inviter=a.id),
 (SELECT count(*) FROM accounts c WHERE c.inviter=a.id AND `+validInvitation+`),
 a.member_bp,CASE WHEN a.referral_override THEN a.referral_bp ELSE r.bp END FROM accounts a CROSS JOIN referral_policy r WHERE a.id=$1`, q.account).Scan(&v.Balance, &v.Commission, &v.Code, &v.Pending, &v.Debt, &v.Disabled, &v.All, &v.Policy, &custom, &v.Invited, &v.Valid, &v.MemberBP, &v.ReferralBP)
	if v.Policy != nil {
		v.Policy.CouponID = 0
		if custom {
			v.Policy.Kinds = nil
		}
	}
	if v.Disabled {
		v.ReferralBP = 0
	}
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
	_, e := s.DB.Exec(q, "INSERT INTO gifts(hash,amount,expires,suffix,created_by,created_at) VALUES($1,$2,$3,$4,$5,$6)", api.Hash([]byte(v.Code)), v.Amount, v.Until, v.Code[len(v.Code)-4:], q.staff.ID, time.Now().Unix())
	return v, e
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
		policy, e := referralOptions(q, tx)
		if e != nil {
			return e
		}
		if policy.NoTransfer {
			return api.Error{Code: "transfer_disabled"}
		}
		if e = move(q, tx, q.account, "commission", -v.Amount, "transfer", v.Key); e != nil {
			return e
		}
		return moveWithCarry(q, tx, q.account, "balance", v.Amount, v.Amount, "transfer", v.Key)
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
		policy, e := referralOptions(q, tx)
		if e != nil {
			return e
		}
		if policy.NoWithdrawal {
			return api.Error{Code: "withdrawal_disabled"}
		}
		if v.Amount < policy.MinWithdrawal {
			return api.Error{Code: "withdrawal_minimum"}
		}
		oid := id()
		if e = move(q, tx, q.account, "commission", -v.Amount, "withdraw", oid); e != nil {
			return e
		}
		_, e = tx.Exec(q, `INSERT INTO withdrawals(id,account_id,op_key,request_hash,amount,method,destination,status,created) VALUES($1,$2,$3,$4,$5,$6,$7,'requested',$8)`, oid, q.account, v.Key, digest(v), v.Amount, v.Method, v.Destination, time.Now().Unix())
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
	if q.decode(&d) != nil || d.Amount < 1 || len(d.Reason) > 600 || (!d.Approve && strings.TrimSpace(d.Reason) == "") {
		return nil, bad
	}
	state := "declined"
	if d.Approve {
		state = "approved"
	}
	e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		var uid, old, reviewer, prior string
		var amount int64
		oid := q.r.PathValue("id")
		if e := tx.QueryRow(q, "SELECT account_id,amount,status,reviewer,reason FROM withdrawals WHERE id=$1 FOR UPDATE", oid).Scan(&uid, &amount, &old, &reviewer, &prior); e != nil {
			if errors.Is(e, pgx.ErrNoRows) {
				return conflict
			}
			return e
		}
		if amount != d.Amount {
			return conflict
		}
		d.Reason = strings.TrimSpace(d.Reason)
		if old == state && reviewer == q.staff.ID && prior == d.Reason {
			return nil
		}
		if old != "requested" {
			return conflict
		}
		var debt int64
		if e := tx.QueryRow(q, "SELECT commission_debt FROM accounts WHERE id=$1 FOR UPDATE", uid).Scan(&debt); e != nil {
			return e
		}
		if debt > 0 && d.Approve {
			return api.Error{Code: "commission_debt"}
		}
		if !d.Approve {
			if e := move(q, tx, uid, "commission", amount, "withdrawal_return", oid); e != nil {
				return e
			}
		}
		if !d.Approve {
			if e := offsetDebt(q, tx, uid, "return", oid, time.Now().Unix()); e != nil {
				return e
			}
		}
		if _, e := tx.Exec(q, "UPDATE withdrawals SET status=$2,decision_at=$3,reviewer=$4,reason=$5 WHERE id=$1", oid, state, time.Now().Unix(), q.staff.ID, d.Reason); e != nil {
			return e
		}
		if d.Approve {
			if _, err := tx.Exec(q, `INSERT INTO payout_events(withdrawal,revision,stage,actor,note,recorded) VALUES($1,1,'waiting',$2,'',$3)`, oid, q.staff.ID, time.Now().Unix()); err != nil {
				return err
			}
		}
		_, e := tx.Exec(q, "UPDATE audit_events SET target=$2,reason=$3 WHERE id=$1", q.auditID, oid, d.Reason)
		return e
	})
	return api.Result{OK: true}, e
}
