package control

import (
	"errors"
	"strings"
	"time"
	"unicode"

	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
)

// Records evidence of an external payment. Never initiates a transfer or posts ledger entries.
func (s *Server) paymentRecord(q *request) (any, error) {
	var d struct {
		Stage, Receipt, Note string
		Revision, Amount     int64
	}
	if q.decode(&d) != nil || d.Revision < 0 || d.Amount < 1 {
		return nil, bad
	}
	d.Receipt = strings.TrimSpace(d.Receipt)
	d.Note = strings.TrimSpace(d.Note)
	if len(d.Note) > 600 || len(d.Receipt) > 128 || strings.IndexFunc(d.Receipt, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) != -1 || (d.Stage == "paid") != (d.Receipt != "") || (d.Stage != "processing" && d.Note == "") {
		return nil, bad
	}
	oid := q.r.PathValue("id")
	e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		var amount, rev int64
		var stage string
		err := tx.QueryRow(q, "SELECT amount FROM withdrawals WHERE id=$1 AND status='approved' FOR UPDATE", oid).Scan(&amount)
		if errors.Is(err, pgx.ErrNoRows) {
			return conflict
		}
		if err != nil {
			return err
		}
		// Read after acquiring the withdrawal lock so concurrent requests see the winning revision.
		err = tx.QueryRow(q, "SELECT revision,stage FROM payout_events WHERE withdrawal=$1 ORDER BY revision DESC LIMIT 1", oid).Scan(&rev, &stage)
		if errors.Is(err, pgx.ErrNoRows) {
			stage = "verify"
		} else if err != nil {
			return err
		}
		if rev != d.Revision || d.Amount != amount {
			return conflict
		}
		switch stage {
		case "waiting":
			if d.Stage != "processing" {
				return conflict
			}
		case "processing":
			if d.Stage != "paid" && d.Stage != "verify" {
				return conflict
			}
		case "verify":
			if d.Stage != "waiting" && d.Stage != "paid" {
				return conflict
			}
		default:
			return conflict
		}
		if _, err = tx.Exec(q, `INSERT INTO payout_events(withdrawal,revision,stage,actor,note,receipt,recorded) VALUES($1,$2,$3,$4,$5,$6,$7)`, oid, rev+1, d.Stage, q.staff.ID, d.Note, d.Receipt, time.Now().Unix()); err != nil {
			return err
		}
		_, err = tx.Exec(q, `UPDATE audit_events SET target=$2,reason=$3 WHERE id=$1`, q.auditID, oid, stage+" → "+d.Stage)
		return err
	})
	return api.Result{OK: true}, e
}
