package operations

import (
	"context"
	"errors"
	"time"

	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Worker struct {
	DB            *pgxpool.Pool
	Cloud         Provider
	Delivery      Delivery
	MonthlyBudget int64
}
type task struct {
	api.ResourceJob
	lease, owner string
	create       bool
}

var ErrLease = errors.New("lease was replaced")

func (w Worker) acquire(ctx context.Context, now int64) (task, error) {
	var t task
	e := pgx.BeginFunc(ctx, w.DB, func(tx pgx.Tx) error {
		var owner, job string
		provider := "lab"
		if _, ok := w.Cloud.(*Broker); ok {
			provider = "managed"
		}
		e := tx.QueryRow(ctx, `SELECT id,owner FROM resource_jobs WHERE spec->>'provider'=$2 AND due<=$1 AND state IN ('queued','applying','checking')
    ORDER BY due,updated,id FOR UPDATE SKIP LOCKED LIMIT 1`, now, provider).Scan(&job, &owner)
		if e != nil {
			return e
		}
		t.owner = owner
		t.ResourceJob, e = Job(tx.QueryRow(ctx, "SELECT "+Fields+" FROM resource_jobs WHERE id=$1", job))
		if e != nil {
			return e
		}
		// Committing 'applying' before the external operation fences a crashed
		// worker. A replacement must reconcile, including a crash before send.
		t.create = t.State == "queued"
		next := "checking"
		if t.create {
			next = "applying"
		}
		t.lease = randomID()
		t.ResourceJob, e = Job(tx.QueryRow(ctx, `UPDATE resource_jobs SET attempts=attempts+1,lease=$2,state=$3,due=$4,
    revision=revision+1,updated=$5 WHERE id=$1 RETURNING `+Fields, job, t.lease, next, now+60, now))
		if e != nil {
			return e
		}
		return Event(ctx, tx, t.ResourceJob)
	})
	return t, e
}

func (w Worker) complete(ctx context.Context, t task, v Receipt, err error, now int64) error {
	state, reason, externalID := "active", "", v.ID
	if err != nil {
		state, reason, externalID = "checking", "awaiting_receipt", ""
		if t.create && errors.Is(err, ErrNotSent) {
			state = "queued"
			reason = "not_sent"
		}
		if t.Attempts >= 5 {
			state = "review"
		}
	} else if v.Seal != t.Seal || v.Monthly != t.Spec.Monthly || !external.MatchString(v.ID) {
		state, reason, externalID = "review", "receipt_mismatch", ""
	}
	return w.save(ctx, t, state, reason, externalID, now)
}
func (w Worker) save(ctx context.Context, t task, state, reason, ext string, now int64) error {
	return pgx.BeginFunc(ctx, w.DB, func(tx pgx.Tx) error {
		j, e := Job(tx.QueryRow(ctx, `UPDATE resource_jobs SET state=$3,reason=$4,external_id=$5,updated=$6,due=$7,lease=NULL,revision=revision+1
    WHERE id=$1 AND lease=$2 RETURNING `+Fields, t.ID, t.lease, state, reason, ext, now, now+(1<<min(8, t.Attempts))))
		if errors.Is(e, pgx.ErrNoRows) {
			return ErrLease
		}
		if e != nil {
			return e
		}
		return Event(ctx, tx, j)
	})
}

// RunCloud performs at most one operation. An absent provider never creates a
// resource. The lab provider is available only to an explicitly isolated worker.
func (w Worker) RunCloud(ctx context.Context, now int64) (bool, error) {
	if w.Cloud == nil {
		return false, nil
	}
	t, e := w.acquire(ctx, now)
	if errors.Is(e, pgx.ErrNoRows) {
		return false, nil
	}
	if e != nil {
		return false, e
	}
	if Seal(t.ResourceJob, t.owner) != t.Seal {
		return true, w.save(ctx, t, "review", "seal_mismatch", "", now)
	}
	if t.create {
		if t.owner != "bootstrap" {
			var allowed bool
			if err := w.DB.QueryRow(ctx, `SELECT EXISTS(SELECT FROM staff WHERE id=$1 AND enabled AND (role IN ('manager','ops') OR 'ops'=ANY(extra_roles)))`, t.owner).Scan(&allowed); err != nil {
				return true, err
			}
			if !allowed {
				return true, w.save(ctx, t, "expired", "permission_revoked", "", now)
			}
		}
		if t.Deadline <= now || t.Spec.Expires != 0 && t.Spec.Expires <= now {
			return true, w.save(ctx, t, "expired", "quote_expired", "", now)
		}
		var catalog Catalog
		if b, ok := w.Cloud.(*Broker); ok {
			catalog = b.catalog
		}
		if quote, ok := catalog.Quote(t.Spec, len(catalog) == 0, now); !ok || quote != t.Spec {
			return true, w.save(ctx, t, "review", "quote_changed", "", now)
		}
	}
	c, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var receipt Receipt
	if t.create {
		receipt, e = w.Cloud.Create(c, t.ResourceJob)
	} else {
		receipt, e = w.Cloud.Lookup(c, t.ID)
	}
	return true, w.complete(ctx, t, receipt, e, now)
}

func (w Worker) Run(ctx context.Context) error {
	if w.DB == nil {
		return errors.New("missing worker database")
	}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	scanAt := int64(0)
	for {
		now := time.Now().Unix()
		if now >= scanAt {
			started := time.Now()
			e := w.Observe(ctx, now)
			// Report only the fixed worker heartbeat. Never grant access to backup data.
			if ctx.Err() == nil {
				_, _ = w.DB.Exec(ctx, "UPDATE worker_heartbeat SET observed=$1,elapsed=$2,failures=CASE WHEN $3 THEN failures+1 ELSE 0 END", time.Now().UnixMilli(), time.Since(started).Milliseconds(), e != nil)
			}
			if e != nil {
				return e
			}
			scanAt = now + 15
		}
		for i := 0; i < 12; i++ {
			a, e := w.RunCloud(ctx, time.Now().Unix())
			if e != nil && !errors.Is(e, ErrLease) {
				return e
			}
			b, e := w.Notify(ctx, time.Now().Unix())
			if e != nil && !errors.Is(e, ErrLease) {
				return e
			}
			if !a && !b {
				break
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}
