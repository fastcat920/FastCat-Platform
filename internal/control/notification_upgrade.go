package control

import (
	"context"
	_ "embed"
	"errors"
	"fastcat.local/platform/internal/clouddesk"
	"github.com/jackc/pgx/v5"
	"time"
)

//go:embed notifications_upgrade.sql
var noticeUpgradeSchema string

// The PHP adapter continues owning its own queue. Cache a metadata-only
// projection when the encrypted document's revision changes. The import never
// calls the provider; simultaneous readers and restarts cannot enqueue jobs.
func (s *Server) importPreviousBot(ctx context.Context, _ int64) error {
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		var revision int64
		var b []byte
		err := tx.QueryRow(ctx, `SELECT d.revision,d.state FROM cloud_desk d JOIN notification_import_state u USING(singleton)
 WHERE d.singleton AND d.revision<>u.cloud_revision FOR UPDATE OF u SKIP LOCKED`).Scan(&revision, &b)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		jobs, err := clouddesk.TelegramJobs(b, s.Key.Seed())
		if err != nil {
			return err
		}
		if len(jobs) > 0 {
			_, err = tx.Exec(ctx, `INSERT INTO notification_legacy(source,fingerprint,kind,state,attempts,created,updated)
 SELECT 'telegram',notice_fingerprint(id::text),kind,
 CASE status WHEN 'sent' THEN 'accepted' WHEN 'pending' THEN 'queued' WHEN 'retry' THEN 'queued' WHEN 'failed' THEN 'failed'
 WHEN 'sending' THEN 'sending' WHEN 'cancelled' THEN 'skipped' ELSE 'unknown' END,attempts,created_at,greatest(updated_at,started_at,created_at)
 FROM jsonb_to_recordset($1::jsonb) AS j(id bigint,kind text,created_at bigint,started_at bigint,updated_at bigint,attempts int,status text)
 WHERE id>0 ORDER BY id ON CONFLICT(source,fingerprint) DO UPDATE SET kind=excluded.kind,state=excluded.state,attempts=excluded.attempts,updated=excluded.updated
 WHERE (notification_legacy.kind,notification_legacy.state,notification_legacy.attempts,notification_legacy.updated) IS DISTINCT FROM (excluded.kind,excluded.state,excluded.attempts,excluded.updated)`, jobs)
			if err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, `UPDATE notification_import_state SET cloud_revision=$1 WHERE singleton`, revision)
		return err
	})
}

func (s *Server) legacyNotices(q *request) (any, error) {
	var in struct {
		Before     int64
		Conditions []filterCondition
	}
	if q.decode(&in) != nil || in.Before < 0 {
		return nil, bad
	}
	where, args, err := filterSQL(map[string]filterColumn{
		"member": {"a.member_no", "number"}, "date": {"h.created", "date"}, "source": {"h.source", "choice"}, "state": {"h.state", "choice"}, "kind": {"h.kind", "choice"},
	}, in.Conditions, []any{in.Before})
	if err != nil {
		return nil, err
	}
	synced := s.importPreviousBot(q, 0) == nil
	items, err := projection(q, s.DB, `SELECT h.id,h.created,h.source,h.updated,h.attempts,h.state,
 CASE WHEN h.kind IN ('message','alert','publication','manual','coupon','traffic','expire','visitor','reply','certificate','external','test') THEN h.kind ELSE 'other' END AS kind,
 a.member_no AS member FROM notification_legacy h LEFT JOIN accounts a ON a.id=h.member
 WHERE ($1::bigint=0 OR h.id<$1) `+where+" ORDER BY h.id DESC LIMIT 51", args...)
	if err != nil {
		return nil, err
	}
	return map[string]any{"items": items, "synced": synced}, nil
}

func (s *Server) deliveryOverview(q *request) (any, error) {
	now := time.Now().Unix()
	var total struct {
		Pending  int64 `json:"pending"`
		Late     int64 `json:"late"`
		Unknown  int64 `json:"unknown"`
		Failed   int64 `json:"failed"`
		Invalid  int64 `json:"invalid"`
		Archived int64 `json:"archived"`
	}
	err := s.DB.QueryRow(q, `SELECT
 (SELECT count(*) FROM notification_events WHERE processed=0)+(SELECT count(*) FROM notification_deliveries WHERE state IN ('queued','sending')),
 (SELECT count(*) FROM notification_events WHERE processed=0 AND (due<$1::bigint-180 OR outcome='retrying' AND created<$1::bigint-180))+(SELECT count(*) FROM notification_deliveries WHERE state IN ('queued','sending') AND due<$1-180),
 (SELECT count(*) FROM notification_deliveries WHERE state='unknown' AND updated>=$1-86400),
 (SELECT count(*) FROM notification_deliveries WHERE state='failed' AND updated>=$1-86400),
 (SELECT count(*) FROM notification_events WHERE outcome IN ('unsupported','invalid') AND processed>=$1-86400),
 (SELECT count(*) FROM notification_events WHERE outcome='archive')`, now).Scan(&total.Pending, &total.Late, &total.Unknown, &total.Failed, &total.Invalid, &total.Archived)
	return total, err
}
