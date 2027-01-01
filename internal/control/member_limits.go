package control

import (
	"context"
	"github.com/jackc/pgx/v5"
)

// Omitted fields stay untouched. -1 explicitly returns to the current plan.
// Zero is a valid, unlimited bandwidth override.
type memberLimits struct{ Quota, Devices, Bandwidth *int64 }

func (l *memberLimits) valid() bool {
	valid := func(v *int64, min, max int64) bool { return v == nil || *v == -1 || *v >= min && *v <= max }
	return l != nil && (l.Quota != nil || l.Devices != nil || l.Bandwidth != nil) && valid(l.Quota, 1, 9007199254740991) && valid(l.Devices, 1, 200) && valid(l.Bandwidth, 0, 100000)
}
func (l *memberLimits) apply(ctx context.Context, tx pgx.Tx, id string) error {
	tag, e := tx.Exec(ctx, `UPDATE accounts SET
 custom_quota=CASE WHEN $2::bigint IS NULL THEN custom_quota ELSE nullif($2,-1) END,
 custom_devices=CASE WHEN $3::smallint IS NULL THEN custom_devices ELSE nullif($3,-1) END,
 custom_bandwidth=CASE WHEN $4::integer IS NULL THEN custom_bandwidth ELSE nullif($4,-1) END,
 held_quota=CASE WHEN $2=-1 THEN NULL ELSE held_quota END,
 held_devices=CASE WHEN $3=-1 THEN NULL ELSE held_devices END,
 held_bandwidth=CASE WHEN $4=-1 THEN NULL ELSE held_bandwidth END,
 management_revision=management_revision+1
 WHERE id=$1 AND plan_id<>'未开通'`, id, l.Quota, l.Devices, l.Bandwidth)
	if e != nil {
		return e
	}
	if tag.RowsAffected() != 1 {
		return conflict
	}
	return nil
}
