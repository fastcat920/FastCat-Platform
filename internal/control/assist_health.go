package control

import (
	"context"
	"encoding/hex"
	"slices"

	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
)

func validAssistProbe(p *api.AssistProbe) bool {
	if len(p.Version) != 64 || p.Position < 0 {
		return false
	}
	_, err := hex.DecodeString(p.Version)
	return err == nil
}

// A diagnostic is evidence, not proof of an outage. Resolve only against the
// authenticated member's current network, never the agent's whole inventory.
// Business-disabled agents see only the consented app-side checks.
func (s *Server) analyzeAssistance(q *request, tx pgx.Tx, t api.Thread, grant string, r *api.AssistReport, sample *api.AssistProbe, now int64) (*api.AssistFinding, string, error) {
	f, hint := classifyAssistance(r)
	var joint bool
	err := tx.QueryRow(q, `SELECT g.actor='staff' OR EXISTS(SELECT FROM support_ai_agents a
 WHERE a.id=g.agent_id AND a.revision=g.agent_revision AND a.enabled AND a.business)
 FROM assist_grants g WHERE g.id=$1`, grant).Scan(&joint)
	if err != nil {
		return nil, "", err
	}
	related := ""
	if joint {
		network, e := s.networkSnapshot(q, tx, q.account, q.device, now)
		if e != nil {
			return nil, "", e
		}
		add := func(k, v string) { f.Service = append(f.Service, api.AssistCheck{Code: k, State: v}) }
		add("session", "ok")
		if len(network.Lines) == 0 {
			switch network.Unavailable {
			case "no_plan", "expired", "quota_exhausted":
				add("plan", "blocked")
				f.Issue, hint = "plan", "套餐"
				f.Summary = "面板确认当前套餐不可用，请核对是否开通、已到期或流量用完。"
				f.SummaryEN = "The panel confirms that the plan is unavailable. Check activation, expiry and usage."
			case "no_authorized_line":
				add("entitlement", "blocked")
				f.Issue, hint = "entitlement", ""
				f.Summary = "面板未找到可用的授权线路，请客服核对套餐和权限组。"
				f.SummaryEN = "No enabled server is assigned. Ask support to check your plan and access group."
			default:
				add("availability", "failed")
				f.Issue, hint = "service", ""
				f.Summary = "面板暂无可用线路，请客服检查服务端状态。暂时无需重置本机选择。"
				f.SummaryEN = "There are no available servers. Ask support to check service health before resetting this device."
			}
		} else {
			add("plan", "ok")
			add("entitlement", "ok")
			add("availability", "ok")
			if sample != nil {
				if network.Version != sample.Version {
					// The previous index could now identify a different server.
					add("snapshot", "unknown")
					f.Issue, hint = "changed", ""
					f.Summary = "探测后线路版本发生变化，本次结果无法对应当前线路。请刷新后重新诊断。"
					f.SummaryEN = "The server list changed during this check. Refresh it and check again."
				} else {
					if sample.Position >= len(network.Lines) {
						return nil, "", bad
					}
					add("snapshot", "ok")
					related = network.Lines[sample.Position].ID
					health, e := assistRouteHealth(q, tx, related)
					if e != nil {
						return nil, "", e
					}
					f.Service = append(f.Service, health...)
					if slices.ContainsFunc(health, func(c api.AssistCheck) bool { return c.State == "failed" }) {
						f.Issue, hint = "service", ""
						f.Summary = "服务端检查发现线路环节异常，建议客服先复核节点和转发路径。"
						f.SummaryEN = "The panel found an unhealthy route component. Ask support to check the node and forwarding path."
					}
				}
			}
		}
	}
	result, err := findAssistGuide(q, tx, t, grant, f, hint)
	return result, related, err
}

// Use the same health views as network distribution. A degraded redundant
// branch does not imply the entire route has failed. Missing is unknown.
func assistRouteHealth(ctx context.Context, tx pgx.Tx, line string) ([]api.AssistCheck, error) {
	rows, err := tx.Query(ctx, `SELECT h.scope,CASE WHEN bool_and(h.ready) THEN 'ok' WHEN bool_or(h.ready) THEN 'partial' ELSE 'failed' END
 FROM managed_health h JOIN route_jobs j ON h.job=j.id
 WHERE j.line_id=$1 AND j.state='active' AND h.scope IN ('front','tunnel','exit','outlet')
 GROUP BY h.scope ORDER BY CASE h.scope WHEN 'front' THEN 1 WHEN 'tunnel' THEN 2 WHEN 'exit' THEN 3 ELSE 4 END`, line)
	if err != nil {
		return nil, err
	}
	var out []api.AssistCheck
	for rows.Next() {
		var item api.AssistCheck
		if e := rows.Scan(&item.Code, &item.State); e != nil {
			rows.Close()
			return nil, e
		}
		out = append(out, item)
	}
	if err = rows.Err(); err != nil || len(out) > 0 {
		return out, err
	}
	var status string
	err = tx.QueryRow(ctx, `SELECT CASE WHEN NOT a.enabled THEN 'failed' WHEN s.seen IS NULL OR s.seen<now()-interval '30 seconds' THEN 'unknown'
 WHEN s.healthy AND s.applied=s.desired THEN 'ok' ELSE 'failed' END
 FROM lines l JOIN agents a ON a.id=l.agent_id LEFT JOIN agent_status s ON a.id=s.agent_id WHERE l.id=$1`, line).Scan(&status)
	if err != nil {
		return nil, err
	}
	return []api.AssistCheck{{Code: "agent", State: status}}, nil
}

type assistIncident struct {
	Issue    string `json:"issue"`
	Server   string `json:"server,omitempty"`
	Affected int    `json:"affected"`
	Latest   int64  `json:"latest"`
}

// Show only sets, and only the latest completed check per account in
// each scope. This is an observation; it never changes route availability.
func assistIncidents(ctx context.Context, tx pgx.Tx, now int64) ([]assistIncident, error) {
	rows, err := tx.Query(ctx, `WITH recent AS(
  SELECT DISTINCT ON(t.account_id,j.related_line) j.related_line,j.finished,j.finding->>'issue' issue
  FROM assist_tasks j JOIN support_threads t ON t.id=j.thread_id
  WHERE j.finished>$1::bigint-900 AND j.finished<=$1 AND j.finding IS NOT NULL AND j.state='done' AND t.account_id IS NOT NULL
  ORDER BY t.account_id,j.related_line,j.finished DESC,j.created DESC,j.id
 )
 SELECT r.issue,coalesce(l.name,''),count(*)::int,max(r.finished)
 FROM recent r LEFT JOIN lines l ON l.id=r.related_line
 WHERE r.issue IN('dns','panel','service') OR r.issue='handshake' AND r.related_line<>''
 GROUP BY r.issue,r.related_line,l.name HAVING count(*)>=3 ORDER BY count(*) DESC,max(r.finished) DESC LIMIT 20`, now)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[assistIncident])
}
