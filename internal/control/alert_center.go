package control

import (
	"encoding/json"
	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
	"time"
)

// Match only intersecting observation intervals for the same resource. A
// degraded entry must remain distinct from a whole node being unavailable.
// An unavailable landing can account for several simultaneous line alerts.
// Keep every original identifier so bookmarks and acknowledgements still work.
const issueSource = `WITH monitor AS (
 SELECT i.*,
 CASE WHEN kind='ops.server' THEN 'agent'
 WHEN kind='ops.node' AND subject LIKE 'exit/%' THEN 'exit'
 WHEN kind='ops.node' THEN 'line'
 WHEN kind='ops.gtm' AND subject LIKE 'route/%' THEN 'route_gtm'
 ELSE replace(kind,'ops.','') END category FROM notification_incidents i WHERE raised>0
), keys AS (
 SELECT id,opened,resolved,CASE WHEN kind='agent' THEN 'server/'||object WHEN kind='line' THEN 'line/'||object ELSE 'job/'||object END relation
 FROM operation_alerts WHERE kind IN ('agent','line','expiry','stalled','provision')
 UNION ALL SELECT a.id,a.opened,a.resolved,'exit/'||l.agent_id FROM operation_alerts a JOIN lines l ON l.id=a.object WHERE a.kind='line'
), pairs AS (
 SELECT DISTINCT ON (a.id) a.id,i.id incident FROM keys a JOIN monitor i ON i.source='network' AND
 CASE WHEN i.category='agent' THEN 'server/'||i.resource WHEN i.category IN ('line','exit','cloud') THEN i.subject END=a.relation
 AND (i.closed=0 OR i.closed>a.opened) AND (a.resolved=0 OR a.resolved>i.opened)
 ORDER BY a.id,(i.closed=0) DESC,i.opened DESC,i.id DESC
), legacy AS (
 SELECT p.incident,
 array_agg(a.id ORDER BY a.opened,a.id) ids,array_agg(a.object ORDER BY a.opened,a.id) objects,
 (array_agg(a.kind ORDER BY a.opened,a.id))[1] kind,
 CASE WHEN bool_or(a.level='critical') THEN 'critical' ELSE 'warning' END AS level,
 min(a.opened) opened,CASE WHEN bool_or(a.resolved=0) THEN 0 ELSE max(a.resolved) END resolved,
 CASE WHEN bool_or(a.resolved=0 AND a.acknowledged=0) THEN 0 ELSE max(a.acknowledged) END acknowledged,
 (array_agg(a.staff_id ORDER BY a.acknowledged DESC,a.id))[1] staff_id
 FROM operation_alerts a LEFT JOIN pairs p ON a.id=p.id
 GROUP BY p.incident,CASE WHEN p.incident IS NULL THEN a.id END
), linked AS (
 SELECT COALESCE(a.ids[1],'incident-'||i.id) id,
 COALESCE(a.ids,'{}')||CASE WHEN i.id IS NULL THEN '{}'::text[] ELSE ARRAY['incident-'||i.id] END aliases,
 COALESCE(i.category,a.kind) kind,COALESCE(i.resource,a.objects[1]) object,coalesce(a.objects,'{}') objects,
 CASE WHEN i.category IN ('agent','line','exit') THEN 'critical' ELSE coalesce(a.level,'warning') END level,
 least(a.opened,i.opened) opened,coalesce(i.observed,0) observed,
 CASE WHEN a.resolved=0 OR i.closed=0 THEN 0 ELSE greatest(a.resolved,i.closed) END resolved,
 coalesce(i.recovering,0) recovering,(i.id IS NULL OR i.recovered OR (i.closed>0 AND coalesce(a.resolved,0)>0)) recovered,
 CASE WHEN a.resolved=0 AND a.acknowledged=0 OR i.closed=0 AND i.acknowledged=0 THEN 0 ELSE greatest(i.acknowledged,a.acknowledged) END acknowledged,
 CASE WHEN coalesce(i.acknowledged,0)>coalesce(a.acknowledged,0) THEN i.staff_id ELSE a.staff_id END staff_id,
 coalesce(i.name,'') issue_name,coalesce(i.source,'') source,coalesce(i.subject,'') subject,
 i.id incident,a.ids IS NOT NULL legacy
 FROM legacy a FULL JOIN monitor i ON a.incident=i.id
)
SELECT k.*,CASE WHEN k.resolved>0 THEN CASE WHEN k.recovered THEN 'resolved' ELSE 'closed' END
 WHEN k.acknowledged>0 THEN 'ack' ELSE 'new' END state,(k.resolved=0) active,
 coalesce(s.name,k.staff_id,'') actor,coalesce(nullif(k.issue_name,''),l.name,m.name,j.spec->>'name',k.object) label
 FROM linked k LEFT JOIN staff s ON s.id=k.staff_id LEFT JOIN lines l ON k.kind IN ('line','entry','route_gtm','exit') AND l.id=k.object
 LEFT JOIN machines m ON k.kind IN ('agent','resource') AND m.id=k.object LEFT JOIN resource_jobs j ON j.id=k.object`

const issueNotices = `coalesce((SELECT jsonb_agg(to_jsonb(n) ORDER BY n.created DESC,n.id) FROM (
 SELECT n.id,n.created,n.state,n.attempts,'original' AS channel,0::bigint AS delivery,false AS recovery
 FROM notices n WHERE n.topic='alert' AND EXISTS(SELECT FROM unnest(a.aliases) ref WHERE n.ref IN (ref,ref||'-critical',ref||'-warning'))
 UNION ALL
 SELECT 'event-'||e.id||'-'||coalesce(d.id,0),e.created,coalesce(d.state,nullif(e.outcome,''),'queued'),coalesce(d.attempts,0),coalesce(d.channel,'event'),coalesce(d.id,0),e.kind='ops.recovered'
 FROM notification_events e LEFT JOIN notification_messages m ON m.event_id=e.id LEFT JOIN notification_deliveries d ON d.message_id=m.id
 WHERE e.ref='issue/'||a.incident AND e.kind LIKE 'ops.%'
 ) n),'[]') notices`

func (s *Server) alerts(q *request) (any, error) {
	return projection(q, s.DB, `SELECT a.*,`+issueNotices+` FROM (`+issueSource+`) a WHERE $1 OR a.kind='configuration' ORDER BY active DESC, opened DESC,id LIMIT 500`, q.staff.HasRole("ops"))
}

func (s *Server) searchAlerts(q *request) (any, error) {
	src := issueSource
	if !q.staff.HasRole("ops") {
		src += " WHERE k.kind='configuration'"
	}
	return s.searchHistory(q, src, "active DESC, opened DESC,id", map[string]filterColumn{
		"object": {"object", "text"}, "label": {"label", "text"}, "id": {"id", "text"}, "kind": {"kind", "choice"}, "level": {"level", "choice"},
		"state": {"state", "choice"}, "active": {"active", "bool"}, "opened": {"opened", "date"}, "actor": {"actor", "text"},
	})
}

func (s *Server) alertDetail(q *request) (any, error) {
	var value json.RawMessage
	err := s.DB.QueryRow(q, `WITH a AS (SELECT * FROM (`+issueSource+`) p WHERE $1=ANY(p.aliases) AND ($2 OR p.kind='configuration')),
 affected_hosts AS (
 SELECT object AS host FROM a WHERE kind IN ('agent','resource')
 UNION SELECT c.machine_id FROM a JOIN cloud_instances c ON c.instance=a.object AND c.account_id::text=split_part(a.source,'/',2)
 AND c.region=split_part(a.source,'/',4) AND c.project=split_part(a.source,'/',5) WHERE a.kind='cloud'
 ), ids AS (
 SELECT unnest(array_append(a.objects,a.object)) FROM a WHERE kind IN ('entry','route_gtm','line','exit')
 UNION SELECT l.id FROM a JOIN lines l ON a.subject='exit/'||l.agent_id AND l.enabled AND l.retired_at IS NULL WHERE a.kind='exit'
 UNION SELECT j.line_id FROM affected_hosts f JOIN route_slots h ON h.host_id=f.host AND h.enabled JOIN route_jobs j ON j.id=h.job AND j.state IN ('pending','active')
 ), impact AS (SELECT l.id,l.name FROM lines l WHERE l.id IN (SELECT * FROM ids))
 SELECT to_jsonb(detail) FROM (SELECT a.*,`+issueNotices+`,
 coalesce((SELECT jsonb_agg(to_jsonb(x) ORDER BY x.name,x.id) FROM impact x),'[]') nodes,
 (SELECT count(DISTINCT u.id) FROM impact x JOIN authorized_account_lines v ON x.id=v.line_id JOIN accounts u ON u.id=v.account_id WHERE NOT u.suspended AND u.expires>extract(epoch FROM now())) members
 FROM a) detail`, q.r.PathValue("id"), q.staff.HasRole("ops")).Scan(&value)
	if err == pgx.ErrNoRows {
		return nil, bad
	}
	return value, err
}

// One confirmation covers the sources present in this snapshot. A later
// escalation resets its own acknowledgment and surfaces as unconfirmed.
func (s *Server) ackAlert(q *request) (any, error) {
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		var ids []string
		var incident int64
		err := tx.QueryRow(q, `SELECT aliases,coalesce(incident,0) FROM (`+issueSource+`) k WHERE $1=ANY(aliases) AND active AND ($2 OR kind='configuration') AND (acknowledged=0 OR staff_id=$3)`, q.r.PathValue("id"), q.staff.HasRole("ops"), q.staff.ID).Scan(&ids, &incident)
		if err == pgx.ErrNoRows {
			return conflict
		}
		if err != nil {
			return err
		}
		now := time.Now().Unix()
		old, err := tx.Exec(q, `UPDATE operation_alerts SET acknowledged=$2,staff_id=$3 WHERE id=ANY($1) AND resolved=0 AND acknowledged=0`, ids, now, q.staff.ID)
		if err != nil {
			return err
		}
		recent, err := tx.Exec(q, `UPDATE notification_incidents SET acknowledged=$2,staff_id=$3 WHERE id=$1 AND closed=0 AND acknowledged=0`, incident, now, q.staff.ID)
		if err != nil {
			return err
		}
		if recent.RowsAffected()+old.RowsAffected() == 0 {
			var ok bool
			if err = tx.QueryRow(q, `SELECT EXISTS(SELECT FROM (`+issueSource+`) k WHERE $1=ANY(aliases) AND active AND staff_id=$2 AND acknowledged>0)`, q.r.PathValue("id"), q.staff.ID).Scan(&ok); err != nil {
				return err
			}
			if !ok {
				return conflict
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return api.Result{OK: true}, nil
}
