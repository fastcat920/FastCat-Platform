package cutover

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/media"
	"github.com/jackc/pgx/v5"
)

//go:embed read.sql
var readSQL string

// Images have already been decoded, dimension checked and re-encoded by
// the same normalizer as the support API. Exclude all transport secrets.
func expected(a Member, p api.CatalogItem) (string, error) {
	var ledger, history, orders, coupons, gifts, withdrawals [][]any
	for _, l := range a.Ledger {
		ledger = append(ledger, []any{l.Pocket, l.Change, l.After, l.Event, entryReference(l), l.Created})
	}
	for _, o := range a.Orders {
		q := o.Quote
		if q.CouponID != "" {
			q.CouponID = mapped("coupon", q.CouponID)
		}
		orders = append(orders, []any{mapped("order", o.ID), q, o.State, o.Created, o.Expires, o.Paid})
	}
	for _, c := range a.Coupons {
		d := c.Data
		d.ID = mapped("coupon", d.ID)
		coupons = append(coupons, []any{d, optional("order", c.Used)})
	}
	for _, w := range a.Withdrawals {
		withdrawals = append(withdrawals, []any{mapped("withdrawal", w.ID), w.Amount, w.Method, w.State, w.Created})
	}
	for _, g := range a.Gifts {
		gifts = append(gifts, []any{g.Hash, g.Amount, g.Expires})
	}
	for _, h := range a.History {
		var mime, photo string
		if h.Photo != nil {
			f, e := media.Photo(h.Photo)
			if e != nil {
				return "", e
			}
			mime = f.Type
			photo = base64.StdEncoding.EncodeToString(f.Image)
		}
		history = append(history, []any{h.Staff, h.Text, h.At, mime, photo})
	}
	for _, rows := range [][][]any{orders, gifts, withdrawals} {
		slices.SortFunc(rows, func(i, j []any) int { return strings.Compare(i[0].(string), j[0].(string)) })
	}
	slices.SortFunc(coupons, func(i, j []any) int { return strings.Compare(i[0].(api.Coupon).ID, j[0].(api.Coupon).ID) })
	b, e := json.Marshal(map[string]any{
		"old": a.ID, "account": mapped("account", a.ID), "plan": a.Plan, "quota": p.Quota, "limit": p.Devices,
		"expires": a.Expires, "reset_at": a.ResetAt, "period": a.Period, "used": a.Used,
		"balance": a.Balance, "commission": a.Commission, "member_bp": a.MemberBP, "referral_bp": a.ReferralBP,
		"all_orders": a.AllOrders, "inviter": optional("account", a.Inviter), "invite_code": a.InviteCode,
		"disabled": a.Suspended, "inventory": a.Devices, "ledger": ledger, "traffic": nil,
		"orders": orders, "coupons": coupons, "withdrawals": withdrawals, "gifts": gifts, "history": history,
	})
	if e != nil {
		return "", e
	}
	return normalized(b)
}
func optional(kind, old string) string {
	if old == "" {
		return ""
	}
	return mapped(kind, old)
}
func normalized(b []byte) (string, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var v map[string]any
	if e := dec.Decode(&v); e != nil {
		return "", e
	}
	return fingerprint(v), nil
}

type Record struct {
	ID                     string
	Target                 string
	Owner                  string
	Initial                string
	Wave                   int
	OK, Pending, Available bool
	Data                   json.RawMessage
}
type Evidence struct {
	Revision   string `json:"revision"`
	Owner      string `json:"owner"`
	Batch      string `json:"batch"`
	Wave       int    `json:"wave"`
	Digest     string `json:"digest"`
	Count      int    `json:"count"`
	Changed    int    `json:"changed"`
	Balance    int64  `json:"balance"`
	Commission int64  `json:"commission"`
	Traffic    int64  `json:"bytes"`
}
type Bundle struct {
	Evidence
	Rows []Record `json:"-"`
}

func read(ctx context.Context, tx pgx.Tx, batch string, wave int, needLine bool) (Bundle, error) {
	var b Bundle
	if !code.MatchString(batch) || wave < 0 || wave > 100 {
		return b, ErrState
	}
	rows, e := tx.Query(ctx, readSQL, batch, wave)
	if e != nil {
		return b, e
	}
	b.Rows, e = pgx.CollectRows(rows, pgx.RowToStructByPos[Record])
	if e != nil {
		return b, e
	}
	b.Batch = batch
	b.Wave = wave
	b.Count = len(b.Rows)
	if b.Count == 0 {
		return b, ErrState
	}
	if e = tx.QueryRow(ctx, "SELECT previous FROM handovers WHERE batch=$1", batch).Scan(&b.Revision); e != nil {
		return b, e
	}
	b.Owner = b.Rows[0].Owner
	var sealed []string
	for i, r := range b.Rows {
		if r.Owner != b.Owner {
			b.Owner = "mixed"
		}
		if !r.OK {
			return b, fmt.Errorf("%w: entry %d", ErrMismatch, i)
		}
		if r.Pending {
			return b, fmt.Errorf("%w: pending operation", ErrHold)
		}
		if needLine && !r.Available {
			return b, fmt.Errorf("%w: no healthy route", ErrHold)
		}
		hash, err := normalized(r.Data)
		if err != nil {
			return b, err
		}
		if hash != r.Initial {
			b.Changed++
		}
		var v struct{ Balance, Commission, Used int64 }
		if e = json.Unmarshal(r.Data, &v); e != nil {
			return b, e
		}
		if v.Used > 1<<62-b.Traffic || v.Balance > maxMoney || v.Commission > maxMoney {
			return b, ErrMismatch
		}
		b.Balance += v.Balance
		b.Commission += v.Commission
		b.Traffic += v.Used
		sealed = append(sealed, hash)
	}
	b.Digest = fingerprint([]any{Format, batch, wave, sealed})
	return b, nil
}
func (m Manager) Audit(ctx context.Context, batch string, wave int) (Evidence, error) {
	var b Bundle
	e := pgx.BeginTxFunc(ctx, m.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var err error
		b, err = read(ctx, tx, batch, wave, true)
		if err != nil {
			return err
		}
		if err = checkAccess(ctx, tx, batch); err != nil {
			return err
		}
		return verifyLog(ctx, tx, batch)
	})
	if e != nil {
		return Evidence{}, e
	}
	return b.Evidence, nil
}

// A receipt covers this export, wave, exact business state and predecessor.
// Wall time is audit metadata, never part of the state identity.
func seal(batch string, wave int, op, value, prev string) string {
	return fingerprint([]any{Format, batch, wave, op, value, prev})
}
func logStep(ctx context.Context, tx pgx.Tx, batch string, wave int, op, value string) error {
	var prev string
	if err := tx.QueryRow(ctx, "SELECT previous FROM handovers WHERE batch=$1 FOR UPDATE", batch).Scan(&prev); err != nil {
		return err
	}
	h := seal(batch, wave, op, value, prev)
	if _, e := tx.Exec(ctx, "INSERT INTO handover_events(batch,wave,operation,digest,previous,seal) VALUES($1,$2,$3,$4,$5,$6)", batch, wave, op, value, prev, h); e != nil {
		return e
	}
	_, e := tx.Exec(ctx, "UPDATE handovers SET previous=$2 WHERE batch=$1", batch, h)
	return e
}
func verifyLog(ctx context.Context, tx pgx.Tx, batch string) error {
	var last, origin, prior string
	if err := tx.QueryRow(ctx, "SELECT previous,digest FROM handovers WHERE batch=$1", batch).Scan(&last, &origin); err != nil {
		return err
	}
	rows, e := tx.Query(ctx, "SELECT wave,operation,digest,previous,seal FROM handover_events WHERE batch=$1 ORDER BY seq", batch)
	if e != nil {
		return e
	}
	defer rows.Close()
	for rows.Next() {
		var wave int
		var op, value, prev, cur string
		if e = rows.Scan(&wave, &op, &value, &prev, &cur); e != nil {
			return e
		}
		if prev != prior || cur != seal(batch, wave, op, value, prev) || prior == "" && (op != "stage" || value != origin) {
			return ErrMismatch
		}
		prior = cur
	}
	if e = rows.Err(); e != nil {
		return e
	}
	if prior != last || last == "" {
		return errors.Join(ErrMismatch, errors.New("invalid handoff history"))
	}
	return nil
}
