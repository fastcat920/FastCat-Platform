package operations

import (
	"context"
	"github.com/jackc/pgx/v5"
)

// Open and resolve by stable cause and subject. Acknowledging a symptom never
// reports the underlying resource as healthy.
const issues = `
 SELECT 'expiry',id,CASE WHEN (spec->>'expires')::bigint <=$1::bigint THEN 'critical' ELSE 'warning' END
 FROM resource_jobs WHERE state='active' AND (spec->>'expires')::bigint BETWEEN 1 AND $1+604800
 UNION ALL SELECT 'provision',id,'critical' FROM resource_jobs WHERE state='review'
 UNION ALL SELECT 'stalled',id,'warning' FROM resource_jobs WHERE state IN ('queued','applying','checking') AND updated<$1-180
 UNION ALL SELECT 'agent',a.id,'critical' FROM agents a LEFT JOIN agent_status s ON a.id=s.agent_id
 WHERE a.enabled AND a.scope<>'' AND (s.agent_id IS NULL OR s.seen IS NULL OR s.seen<to_timestamp($1::bigint)-interval '30 seconds'
 OR NOT s.healthy OR s.desired<>s.applied)
 UNION ALL SELECT 'line',l.id,'critical' FROM lines l WHERE l.enabled AND NOT EXISTS(SELECT 1 FROM available_lines v WHERE v.id=l.id)
 UNION ALL SELECT 'budget','monthly','warning' WHERE $2::bigint>0 AND
  (SELECT coalesce(sum((spec->>'monthly')::bigint),0) FROM resource_jobs WHERE state IN ('active','queued','applying','checking','review'))>$2
 UNION ALL SELECT 'configuration',deployment,CASE WHEN expires<=$1 THEN 'critical' ELSE 'warning' END
 FROM (SELECT DISTINCT ON(deployment) deployment,(summary->>'expires')::bigint AS expires FROM release_history ORDER BY deployment,revision DESC) cfg
 WHERE expires<=$1+86400
 UNION ALL SELECT 'delivery','outbox','warning' WHERE EXISTS(SELECT 1 FROM notices WHERE state='failed')
`

type issue struct{ Kind, Object, Level string }

func (w Worker) Observe(ctx context.Context, now int64) error {
	return pgx.BeginFunc(ctx, w.DB, func(tx pgx.Tx) error {
		if _, e := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(62381113)"); e != nil {
			return e
		}
		if _, e := tx.Exec(ctx, `UPDATE resource_jobs SET state='expired',updated=$1,revision=revision+1 WHERE state='preview' AND deadline<=$1`, now); e != nil {
			return e
		}
		rows, e := tx.Query(ctx, issues, now, w.MonthlyBudget)
		if e != nil {
			return e
		}
		current, e := pgx.CollectRows(rows, pgx.RowToStructByPos[issue])
		if e != nil {
			return e
		}
		keep := []string{}
		for _, i := range current {
			token := randomID()
			var ref string
			var escalated bool
			e = tx.QueryRow(ctx, `INSERT INTO operation_alerts(id,kind,object,level,opened) VALUES($1,$2,$3,$4,$5)
       ON CONFLICT(kind,object) WHERE resolved=0 DO UPDATE SET
       acknowledged=CASE WHEN operation_alerts.level<>EXCLUDED.level THEN 0 ELSE operation_alerts.acknowledged END,
       staff_id=CASE WHEN operation_alerts.level<>EXCLUDED.level THEN NULL ELSE operation_alerts.staff_id END,
       level=EXCLUDED.level RETURNING id,(id=$1)`, token, i.Kind, i.Object, i.Level, now).Scan(&ref, &escalated)
			if e != nil {
				return e
			}
			keep = append(keep, ref)
			if escalated || i.Level == "critical" {
				if _, e = tx.Exec(ctx, `INSERT INTO notices(id,topic,ref,audience,created) VALUES($1,'alert',$2,'ops',$3) ON CONFLICT(topic,ref,audience) DO NOTHING`, randomID(), ref+"-"+i.Level, now); e != nil {
					return e
				}
			}
		}
		_, e = tx.Exec(ctx, `UPDATE operation_alerts SET resolved=$1 WHERE resolved=0 AND NOT (id=ANY($2::text[]))`, now, keep)
		return e
	})
}
