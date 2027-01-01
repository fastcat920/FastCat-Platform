package control

import (
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
)

// deleteMember revokes access and removes the member from operational lists.
// Keep the anonymized key so historical orders, payouts and audits remain valid.
func (s *Server) deleteMember(q *request) (any, error) {
	var in struct {
		Revision  int64  `json:"revision"`
		ConfirmID string `json:"confirm_id"`
		Reason    string `json:"reason"`
	}
	if !q.staff.HasRole("manager") {
		return nil, forbidden
	}
	uid := q.r.PathValue("id")
	if q.decode(&in) != nil || !shortName.MatchString(uid) || in.Revision < 1 || in.ConfirmID == "" {
		return nil, bad
	}
	in.Reason = strings.TrimSpace(in.Reason)
	if in.Reason == "" || utf8.RuneCountInString(in.Reason) > 100 || strings.ContainsAny(in.Reason, "\r\n\t") {
		return nil, bad
	}
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if e := lockPlan(q, tx); e != nil {
			return e
		}
		// Serialize with memberRights and staff role changes.
		if _, e := tx.Exec(q, "SELECT pg_advisory_xact_lock(62381118)"); e != nil {
			return e
		}
		if q.staff.ID != "bootstrap" {
			var allowed bool
			if e := tx.QueryRow(q, "SELECT EXISTS(SELECT FROM staff WHERE id=$1 AND enabled AND role='manager' AND account_id IS DISTINCT FROM $2)", q.staff.ID, uid).Scan(&allowed); e != nil {
				return e
			}
			if !allowed {
				return forbidden
			}
		}
		var unsettled bool
		e := tx.QueryRow(q, `SELECT balance>0 OR commission>0 OR EXISTS(
 SELECT FROM withdrawals w WHERE w.account_id=a.id AND w.status='approved'
 AND NOT EXISTS(SELECT FROM payout_events p WHERE p.withdrawal=w.id AND p.stage='paid'))
 FROM accounts a WHERE a.id=$1 AND a.member_no::text=$2 AND a.management_revision=$3 AND a.deleted_at=0 FOR UPDATE`,
			uid, in.ConfirmID, in.Revision).Scan(&unsettled)
		if errors.Is(e, pgx.ErrNoRows) {
			return conflict
		}
		if e != nil {
			return e
		}
		local := *q
		local.account = uid
		if e = closeLockedAccount(&local, tx, unsettled); e != nil {
			return e
		}
		if _, e = tx.Exec(q, "INSERT INTO plans(id,name,device_limit,quota) VALUES('未开通','未开通',3,1) ON CONFLICT DO NOTHING"); e != nil {
			return e
		}
		if _, e = tx.Exec(q, `UPDATE accounts SET deleted_at=$2,plan_id='未开通',expires=0,reset_at=0,
 custom_quota=NULL,custom_devices=NULL,custom_bandwidth=NULL,management_revision=management_revision+1 WHERE id=$1`, uid, time.Now().Unix()); e != nil {
			return e
		}
		tag, e := tx.Exec(q, "UPDATE audit_events SET reason=$1 WHERE id=$2 AND outcome='started'", in.Reason, q.auditID)
		if e == nil && tag.RowsAffected() != 1 {
			return conflict
		}
		return e
	})
	return api.Result{OK: true}, err
}
