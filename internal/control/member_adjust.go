package control

import (
	"errors"
	"fastcat.local/platform/api"
	"fmt"
	"github.com/jackc/pgx/v5"
	"strings"
	"time"
)

func (s *Server) memberTraffic(q *request) (any, error) {
	return s.trafficFor(q, q.r.PathValue("id"))
}

func (s *Server) trafficFor(q *request, account string) (any, error) {
	return s.inspectRow(q, `SELECT a.used,p.quota+a.bonus_bytes quota,coalesce((SELECT jsonb_agg(t ORDER BY t.day DESC) FROM (
 SELECT day,sum(up) AS up,sum(down) AS down,sum(billed) AS billed FROM (
 SELECT (b.received_at AT TIME ZONE 'UTC')::date AS day,b.up,b.down,coalesce(b.billed,b.up+b.down) billed
 FROM devices d JOIN sessions x ON x.device_id=d.id JOIN grants g ON g.session_digest=x.digest JOIN usage_batches b ON b.grant_id=g.id
 WHERE d.account_id=a.id AND b.received_at>=(((now() AT TIME ZONE 'UTC')::date-29)::timestamp AT TIME ZONE 'UTC')
 UNION ALL SELECT day,up,down,billed FROM imported_daily_usage
 WHERE account_id=a.id AND day>=(now() AT TIME ZONE 'UTC')::date-29
 ) days GROUP BY 1) t),'[]'::jsonb) AS days FROM accounts a JOIN account_plans p ON p.account_id=a.id WHERE a.id=$1 AND a.closed_at=0`, account)
}

func (s *Server) adjustAccount(q *request) (any, error) {
	var in struct {
		Action, Reason, Plan             string
		Revision, Amount, Before, Period int64
	}
	if !q.staff.HasRole("manager") {
		return nil, forbidden
	}
	if q.decode(&in) != nil || in.Revision < 1 || strings.TrimSpace(in.Reason) == "" || len(in.Reason) > 300 || strings.ContainsAny(in.Reason, "\n\r\t") {
		return nil, bad
	}
	uid := q.r.PathValue("id")
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if e := lockPlan(q, tx); e != nil {
			return e
		}
		var balance, carried, used, period, expires int64
		var plan string
		e := tx.QueryRow(q, `SELECT balance,carried_balance,used,period,plan_id,expires FROM accounts WHERE id=$1 AND management_revision=$2 AND closed_at=0 AND NOT EXISTS(SELECT FROM staff WHERE account_id=$1 AND enabled) FOR UPDATE`, uid, in.Revision).Scan(&balance, &carried, &used, &period, &plan, &expires)
		if errors.Is(e, pgx.ErrNoRows) {
			return conflict
		}
		if e != nil {
			return e
		}
		now := time.Now().Unix()
		var after int64
		switch in.Action {
		case "balance":
			if in.Amount == 0 || in.Amount > 100000000 || in.Amount < -100000000 {
				return bad
			}
			if in.Before != balance {
				return conflict
			}
			// Manual credit does not generate commission. Spend that portion first on deduction.
			if e = moveWithCarry(q, tx, uid, "balance", in.Amount, max(in.Amount, -carried), "manual_adjust", q.auditID); e != nil {
				return e
			}
			after = balance + in.Amount
		case "reset":
			if in.Amount != 0 || plan == "未开通" || plan != in.Plan || expires <= now || used == 0 || in.Before != used || in.Period != period {
				return conflict
			}
			local := *q
			local.account = uid
			if e = noteReset(&local, tx, now); e != nil {
				return e
			}
			if _, e = tx.Exec(q, "UPDATE accounts SET period=period+1,bonus_bytes="+carryTraffic+",used=0 WHERE id=$1", uid); e != nil {
				return e
			}
			if _, e = tx.Exec(q, `UPDATE grants SET expires=$2 WHERE expires>$2 AND session_digest IN (SELECT x.digest FROM sessions x JOIN devices d ON d.id=x.device_id WHERE d.account_id=$1)`, uid, now); e != nil {
				return e
			}
		default:
			return bad
		}
		if _, e = tx.Exec(q, "UPDATE accounts SET management_revision=management_revision+1 WHERE id=$1", uid); e != nil {
			return e
		}
		_, e = tx.Exec(q, "UPDATE audit_events SET target=$1,reason=$2 WHERE id=$3", uid, fmt.Sprintf("%s %d → %d · %s", in.Action, in.Before, after, in.Reason), q.auditID)
		return e
	})
	return api.Result{OK: true}, err
}
