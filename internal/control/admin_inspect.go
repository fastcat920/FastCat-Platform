package control

import (
	"encoding/json"
	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
	"time"
)

func (s *Server) inspectRow(q *request, statement string, args ...any) (any, error) {
	var row json.RawMessage
	err := s.DB.QueryRow(q, "SELECT to_jsonb(r) FROM ("+statement+") r", args...).Scan(&row)
	if err == pgx.ErrNoRows {
		return nil, api.Error{Code: "not_found"}
	}
	return row, err
}

// A user's override replaces both direct and inherited plan access. Join the same
// view used by grant issuance, never infer access from public group membership.
func (s *Server) entitlements(q *request) (any, error) {
	return s.inspectRow(q, `SELECT a.id,a.email,a.member_no,a.plan_id plan,p.name plan_name,p.bandwidth_mbps,p.device_limit,p.quota monthly_quota,
  (SELECT string_agg(name,'、' ORDER BY name) FROM access_groups WHERE id=ANY(a.held_groups)) held_group_names,a.held_groups IS NOT NULL groups_held,a.held_quota,a.held_devices,a.held_bandwidth,a.custom_quota,a.custom_devices,a.custom_bandwidth,
  p.base_quota,p.base_devices,p.base_bandwidth,a.expires,a.suspended,a.management_revision revision,a.period,a.used,p.quota+a.bonus_bytes quota,
  a.balance,a.commission,a.member_bp,CASE WHEN a.referral_override THEN a.referral_bp ELSE r.bp END referral_bp,
  coalesce(g.name,'') override,
  CASE WHEN a.suspended THEN '已停用' WHEN a.plan_id='未开通' THEN '未开通套餐'
       WHEN a.expires<=$2 THEN '套餐已到期' WHEN a.used>=p.quota+a.bonus_bytes THEN '流量已用完' ELSE '' END restriction,
  coalesce((SELECT jsonb_agg(jsonb_build_object('id',l.id,'name',l.name,'enabled',l.enabled,
    'available',l.enabled AND EXISTS(SELECT FROM available_lines v JOIN agents ag ON ag.id=v.agent_id AND ag.enabled WHERE v.id=l.id),
    'direct',u.group_id IS NULL AND EXISTS(SELECT FROM plan_lines d WHERE d.plan_id=p.id AND d.line_id=l.id),
    'groups',ARRAY(SELECT b.name FROM access_lines al JOIN access_groups b ON b.id=al.group_id JOIN account_plan_groups ap ON ap.group_id=b.id
      WHERE u.group_id IS NULL AND al.line_id=l.id AND ap.account_id=a.id ORDER BY b.name))
    ORDER BY l.display_rank,l.name,l.id)
   FROM authorized_account_lines m JOIN lines l ON l.id=m.line_id WHERE m.account_id=a.id AND l.retired_at IS NULL),'[]'::jsonb) nodes
  FROM accounts a JOIN account_plans p ON p.account_id=a.id LEFT JOIN account_access u ON u.account_id=a.id
  LEFT JOIN access_groups g ON g.id=u.group_id CROSS JOIN referral_policy r WHERE a.id=$1 AND a.closed_at=0`, q.r.PathValue("id"), time.Now().Unix())
}

// Keep ledger amounts, refunds and eligibility dates attached to the original
// order. A subsequent purchase may have changed the user's current plan.
func (s *Server) orderHistory(q *request) (any, error) {
	return s.inspectRow(q, `SELECT o.id,ep.revision channel_revision,o.status state,coalesce(o.payment_ref,'') reference,
    coalesce((SELECT jsonb_agg(jsonb_build_object('amount',f.amount,'state',f.state,'reference',f.reference,'created',f.created,'reviewed',f.reviewed_at) ORDER BY f.created,f.reference)
      FROM refunds f WHERE f.order_id=o.id),'[]'::jsonb) refunds,
    (SELECT jsonb_build_object('net',sum(r.net),'original',sum(r.original),'basis',max(r.basis),'bp',sum(r.bp),'settled',max(r.settled),'due',max(r.due),'cancelled',bool_and(r.cancelled))
      FROM reward_history r WHERE r.order_id=o.id HAVING count(*)>0) reward
    FROM orders o LEFT JOIN epay_orders ep ON ep.order_id=o.id WHERE o.id=$1`, q.r.PathValue("id"))
}
