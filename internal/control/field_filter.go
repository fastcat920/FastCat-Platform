package control

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

type filterCondition struct {
	Field string `json:"field"`
	Op    string `json:"op"`
	Value string `json:"value"`
	End   int64  `json:"end,omitempty"`
}
type filterColumn struct{ expr, kind string }

const memberStateSQL = `CASE
 WHEN a.closed_at>0 THEN 'closed'
 WHEN a.suspended THEN 'suspended'
 WHEN a.plan_id='未开通' THEN 'no_plan'
 WHEN a.expires<=$4 THEN 'expired'
 WHEN a.used>=p.quota+a.bonus_bytes THEN 'quota_exhausted'
 ELSE 'active' END`

var memberFilterFields = map[string]filterColumn{
	"bandwidth":  {"p.bandwidth_mbps", "number"},
	"balance":    {"a.balance", "money"},
	"commission": {"a.commission", "money"},
	"custom":     {"a.custom_quota IS NOT NULL OR a.custom_devices IS NOT NULL OR a.custom_bandwidth IS NOT NULL", "bool"},
	"held":       {"a.held_groups IS NOT NULL OR a.held_quota IS NOT NULL OR a.held_devices IS NOT NULL OR a.held_bandwidth IS NOT NULL", "bool"},
	"email":      {"a.email", "text"},
	"id":         {"a.member_no", "number"},
	"account":    {"a.id", "text"},
	"state":      {memberStateSQL, "choice"},
	"plan":       {"a.plan_id", "choice"},
	"access_no":  {"SELECT g.number FROM account_access u JOIN access_groups g ON g.id=u.group_id WHERE u.account_id=a.id", "number"},
	"access":     {"coalesce((SELECT group_id FROM account_access WHERE account_id=a.id),'')", "text"},
	"group":      {"coalesce((SELECT g.name FROM access_groups g JOIN account_access u ON u.group_id=g.id WHERE u.account_id=a.id),'跟随套餐')", "text"},
	"admin":      {"EXISTS(SELECT FROM staff s WHERE s.account_id=a.id AND s.enabled AND s.role='manager')", "bool"},
	"staff":      {"EXISTS(SELECT FROM staff s WHERE s.account_id=a.id AND s.enabled AND s.employee)", "bool"},
	"user":       {"NOT EXISTS(SELECT FROM staff s WHERE s.account_id=a.id AND s.enabled)", "bool"},
	"quota":      {"p.quota+a.bonus_bytes", "gb"}, "used": {"a.used", "gb"}, "remaining": {"greatest(p.quota+a.bonus_bytes-a.used,0)", "gb"},
	"devices":    {"SELECT count(*) FROM active_devices d WHERE d.account_id=a.id", "number"},
	"limit":      {"p.device_limit", "number"},
	"registered": {"a.registered_at", "date"}, "expires": {"a.expires", "date"},
}
var orderFilterFields = map[string]filterColumn{
	"record_no": {"n.number", "number"},
	"channel":   {"(SELECT channel FROM epay_settings WHERE revision=ep.revision)", "text"},
	"promotion": {"(o.quote->>'promotion_id')::bigint", "number"},
	"number":    {"coalesce(o.order_no,o.id)", "text"}, "id": {"o.id", "text"}, "email": {"a.email", "text"}, "member": {"a.member_no", "number"},
	"merchant": {"coalesce(ep.merchant_number,'')", "text"}, "reference": {"coalesce(o.payment_ref,'')", "text"},
	"plan":   {"coalesce(nullif(o.quote->>'plan_name',''),p.name,'')", "text"},
	"action": {"CASE WHEN o.quote->>'action'='purchase' THEN coalesce(o.quote->>'kind','legacy') ELSE o.quote->>'action' END", "choice"},
	"state":  {"CASE WHEN o.status='pending' AND o.expires<=extract(epoch FROM now())::bigint THEN 'expired' ELSE o.status END", "choice"}, "refunded": {"EXISTS(SELECT FROM refunds r WHERE r.order_id=o.id)", "bool"},
	"months":     {"(o.quote->>'months')::bigint", "number"},
	"amount":     {"(o.quote->>'final')::bigint", "money"},
	"payable":    {"CASE WHEN o.status='paid' THEN (o.quote->>'payable')::bigint END", "money"},
	"commission": {"SELECT coalesce(sum(net),0) FROM reward_history m WHERE m.settled>0 AND m.order_id=o.id", "money"},
	"created":    {"o.created", "date"}, "paid": {"o.paid", "date"},
}
var numericFilter = regexp.MustCompile("^[0-9]{1,20}([.][0-9]{1,9})?$")

// Identifiers are selected only from server constants. Bind all user values
// before the window functions and cursor limit, including range endpoints.
func filterSQL(fields map[string]filterColumn, conditions []filterCondition, args []any) (string, []any, error) {
	if len(conditions) > 20 {
		return "", nil, bad
	}
	var sql strings.Builder
	bind := func(v any) string { args = append(args, v); return fmt.Sprintf("$%d", len(args)) }
	for _, c := range conditions {
		col, ok := fields[c.Field]
		val := strings.TrimSpace(c.Value)
		if !ok || val == "" || len(val) > 320 || strings.ContainsRune(val, 0) {
			return "", nil, bad
		}
		op := c.Op
		expr := "(" + col.expr + ")"
		switch op {
		case "=", "!=":
		case ">", ">=", "<", "<=":
			if col.kind == "choice" || col.kind == "roles" || col.kind == "text" || col.kind == "bool" {
				return "", nil, bad
			}
		case "contains":
			if col.kind != "text" {
				return "", nil, bad
			}
			sql.WriteString(" AND strpos(lower(" + expr + "),lower(" + bind(val) + "::text))>0")
			continue
		default:
			return "", nil, bad
		}
		var param string
		switch col.kind {
		case "roles":
			lookup := bind(val) + "::text = ANY(string_to_array(" + expr + ",','))"
			if op == "!=" {
				lookup = "NOT (" + lookup + ")"
			}
			sql.WriteString(" AND " + lookup)
			continue
		case "text", "choice":
			param = bind(val) + "::text"
		case "bool":
			if val != "true" && val != "false" {
				return "", nil, bad
			}
			param = bind(val == "true") + "::boolean"
		case "number", "money", "gb":
			if !numericFilter.MatchString(val) {
				return "", nil, bad
			}
			param = bind(val) + "::text::numeric"
			if col.kind == "money" {
				param += "*100"
			} else if col.kind == "gb" {
				param += "*1073741824"
			}
		case "date":
			start, e := strconv.ParseInt(val, 10, 64)
			if e != nil || start < 0 || c.End <= start || c.End-start > 26*3600 {
				return "", nil, bad
			}
			switch op {
			case "=", "!=":
				not := ""
				if op == "!=" {
					not = "NOT "
				}
				sql.WriteString(" AND " + not + "(" + expr + ">=" + bind(start) + " AND " + expr + "<" + bind(c.End) + ")")
				continue
			case ">":
				op = ">="
				param = bind(c.End)
			case "<=":
				op = "<"
				param = bind(c.End)
			default:
				param = bind(start)
			}
		default:
			return "", nil, bad
		}
		sql.WriteString(" AND " + expr + op + param)
	}
	return sql.String(), args, nil
}

func memberSQL(anyMatch bool, rows []filterCondition, args []any) (string, []any, error) {
	if !anyMatch || len(rows) < 2 || len(rows) > 20 {
		return filterSQL(memberFilterFields, rows, args)
	}
	parts := make([]string, 0, len(rows))
	for i := range rows {
		clause, next, e := filterSQL(memberFilterFields, rows[i:i+1], args)
		if e != nil {
			return "", nil, e
		}
		args = next
		parts = append(parts, "("+strings.TrimPrefix(clause, " AND ")+")")
	}
	return " AND (" + strings.Join(parts, " OR ") + ")", args, nil
}
