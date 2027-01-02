package control

import (
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"fastcat.local/platform/internal/clouddesk"
	"github.com/jackc/pgx/v5"
)

func (s *Server) notificationRoutes(m *http.ServeMux) {
	m.HandleFunc("POST /v1/admin/notifications/templates", s.wrap(s.saveNoticeTemplates, "admin"))
	m.HandleFunc("POST /v1/admin/notifications/channel-summary", s.wrap(s.channelSummary, "admin"))
	m.HandleFunc("GET /v1/admin/notifications/status", s.wrap(s.deliveryOverview, "admin"))
	m.HandleFunc("POST /v1/admin/notifications/legacy", s.wrap(s.legacyNotices, "admin"))
	m.HandleFunc("GET /v1/admin/notifications/automation", s.wrap(s.automation, "admin"))
	m.HandleFunc("POST /v1/admin/notifications/automation", s.wrap(s.changeAutomation, "admin"))
	m.HandleFunc("GET /v1/admin/notifications/monitors", s.wrap(s.monitorSettings, "admin"))
	m.HandleFunc("POST /v1/admin/notifications/monitors", s.wrap(s.changeMonitors, "admin"))
	m.HandleFunc("GET /v1/admin/notifications", s.wrap(s.noticeSettings, "admin"))
	m.HandleFunc("POST /v1/admin/notifications/rule", s.wrap(s.saveNoticeRule, "admin"))
	m.HandleFunc("POST /v1/admin/notifications/template", s.wrap(s.saveNoticeTemplate, "admin"))
	m.HandleFunc("POST /v1/admin/notifications/simulate", s.wrap(s.noticeSimulation, "admin"))
	m.HandleFunc("POST /v1/admin/notifications/test", s.wrap(s.testNotice, "admin"))
	m.HandleFunc("POST /v1/admin/notifications/history", s.wrap(s.noticeHistory, "admin"))
	m.HandleFunc("POST /v1/admin/notifications/retry", s.wrap(s.retryNoticeDelivery, "admin"))
}

var noticeChannels = []string{"inbox", "mail", "push", "telegram"}

type noticePolicy struct {
	Kind     string     `json:"kind"`
	Rule     noticeRule `json:"rule"`
	Revision int64      `json:"revision"`
}
type noticeCopy struct {
	Kind     string `json:"kind"`
	Language string `json:"language"`
	Channel  string `json:"channel"`
	Title    string `json:"title"`
	Body     string `json:"body"`
	Revision int64  `json:"revision"`
}

func (s *Server) noticeSettings(q *request) (any, error) {
	groups, err := clouddesk.TelegramChannels(q, s.DB, s.Key.Seed(), 0)
	if err != nil {
		return nil, err
	}
	members, err := projection(q, s.DB, `SELECT s.account_id AS uid,s.name,s.role='manager' AS admin,(s.role='manager' OR (s.employee AND s.role='support')) AS support
 FROM staff s JOIN accounts a ON a.id=s.account_id WHERE s.enabled AND NOT a.suspended AND a.closed_at=0 ORDER BY s.name`)
	if err != nil {
		return nil, err
	}
	copies, err := projection(q, s.DB, "SELECT kind,language,channel,title,body,revision FROM notification_templates ORDER BY kind,language,channel")
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.Query(q, "SELECT kind,config,revision FROM notification_rules")
	if err != nil {
		return nil, err
	}
	saved := map[string]noticePolicy{}
	for rows.Next() {
		var p noticePolicy
		if err := rows.Scan(&p.Kind, &p.Rule, &p.Revision); err != nil {
			rows.Close()
			return nil, err
		}
		p.Rule = p.Rule.withInbox()
		saved[p.Kind] = p
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	keys := []string{}
	for key := range noticeCatalog {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	policies := []noticePolicy{}
	for _, k := range keys {
		p, ok := saved[k]
		if !ok {
			p = noticePolicy{Kind: k, Rule: defaultNoticeRule(k)}
		}
		policies = append(policies, p)
	}
	return map[string]any{"topics": adminTopics, "triggers": memberTriggers, "examples": noticeExamples, "policies": policies, "specs": noticeCatalog, "copies": copies, "groups": groups, "members": members}, nil
}
func uniqueValues[T comparable](vs []T) bool {
	seen := make(map[T]bool, len(vs))
	for _, v := range vs {
		if seen[v] {
			return false
		}
		seen[v] = true
	}
	return true
}
func (s *Server) saveNoticeRule(q *request) (any, error) {
	var v noticePolicy
	if q.decode(&v) != nil {
		return nil, bad
	}
	spec, ok := noticeCatalog[v.Kind]
	r := v.Rule.withInbox()
	if !ok || v.Revision < 0 || len(r.Channels) < 1 || len(r.Channels) > 4 || !uniqueValues(r.Channels) || !uniqueValues(r.Groups) || !uniqueValues(r.Members) || len(r.Members) > 200 || len(r.Groups) > 32 ||
		!slices.Contains([]string{"priority", "parallel", "unread"}, r.Mode) || r.Delay < 0 || r.Delay > 43200 || r.Mode == "unread" && (r.Delay < 30 || !slices.Contains(r.Channels, "inbox")) ||
		r.Cooldown < 0 || r.Cooldown > 86400 || r.QuietStart < 0 || r.QuietEnd < 0 || r.QuietStart > 1439 || r.QuietEnd > 1439 ||
		spec.Audience == "user" && len(r.Members) > 0 || len(r.Groups) > 0 && (spec.Audience != "admin" || !slices.Contains(r.Channels, "telegram")) {
		return nil, bad
	}
	for _, ch := range r.Channels {
		if !slices.Contains(noticeChannels, ch) {
			return nil, bad
		}
	}
	for _, uid := range r.Members {
		if yes, e := noticeAllowed(q, s.DB, uid, spec.Audience); e != nil || !yes {
			return nil, bad
		}
	}
	if len(r.Groups) > 0 {
		groups, err := clouddesk.TelegramChannels(q, s.DB, s.Key.Seed(), 0)
		if err != nil {
			return nil, err
		}
		for _, id := range r.Groups {
			if !slices.ContainsFunc(groups, func(g clouddesk.TelegramChannel) bool { return g.ID == id && g.Enabled }) {
				return nil, bad
			}
		}
	}
	if r.Groups == nil {
		r.Groups = []int64{}
	}
	if r.Members == nil {
		r.Members = []string{}
	}
	return true, pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(q, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", "rule/"+v.Kind); err != nil {
			return err
		}
		_, rev, err := readNoticeRule(q, tx, v.Kind)
		if err != nil {
			return err
		}
		if rev != v.Revision {
			return conflict
		}
		_, err = tx.Exec(q, `INSERT INTO notification_rules(kind,config,revision,updated) VALUES($1,$2,$3,$4) ON CONFLICT(kind)
 DO UPDATE SET config=excluded.config,revision=excluded.revision,updated=excluded.updated`, v.Kind, r, rev+1, time.Now().Unix())
		return err
	})
}

var noticeSlot = regexp.MustCompile(`\{([a-z][a-z0-9_]*)\}`)

func validNoticeCopy(v noticeCopy, spec noticeSpec) bool {
	if utf8.RuneCountInString(v.Title) > 80 || utf8.RuneCountInString(v.Body) > 1500 || strings.ContainsAny(v.Title, "\r\n\x00") || strings.ContainsRune(v.Body, 0) {
		return false
	}
	for _, s := range []string{v.Title, v.Body} {
		if strings.ContainsAny(noticeSlot.ReplaceAllString(s, ""), "{}") {
			return false
		}
		for _, slot := range noticeSlot.FindAllStringSubmatch(s, -1) {
			if !slices.Contains(spec.Fields, slot[1]) {
				return false
			}
		}
	}
	return true
}

// Store together all edits made to one event. Keep the one-template route for older consoles.
func (s *Server) saveNoticeTemplate(q *request) (any, error) {
	var v noticeCopy
	if q.decode(&v) != nil {
		return nil, bad
	}
	return s.writeNoticeCopies(q, []noticeCopy{v})
}
func (s *Server) saveNoticeTemplates(q *request) (any, error) {
	var v struct {
		Copies []noticeCopy `json:"copies"`
	}
	if q.decode(&v) != nil {
		return nil, bad
	}
	return s.writeNoticeCopies(q, v.Copies)
}
func (s *Server) writeNoticeCopies(q *request, copies []noticeCopy) (any, error) {
	if len(copies) < 1 || len(copies) > 6 {
		return nil, bad
	}
	kind := copies[0].Kind
	spec, ok := noticeCatalog[kind]
	if !ok {
		return nil, bad
	}
	paths := map[string]bool{}
	for i := range copies {
		v := &copies[i]
		v.Title = strings.TrimSpace(v.Title)
		v.Body = strings.TrimSpace(v.Body)
		key := v.Channel + "/" + v.Language
		if v.Kind != kind || paths[key] || v.Revision < 0 || v.Channel == "push" || !slices.Contains(noticeChannels, v.Channel) || (v.Language != "zh" && v.Language != "en") || (v.Title == "") != (v.Body == "") || !validNoticeCopy(*v, spec) {
			return nil, bad
		}
		paths[key] = true
	}
	sort.Slice(copies, func(i, j int) bool {
		return copies[i].Channel+copies[i].Language < copies[j].Channel+copies[j].Language
	})
	return true, pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		var changed []string
		var diffs []auditChange
		for _, v := range copies {
			path := v.Channel + "/" + v.Language
			if _, err := tx.Exec(q, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", "copy/"+v.Kind+"/"+path); err != nil {
				return err
			}
			_, rev, err := noticeTemplate(q, tx, v.Kind, v.Channel, v.Language)
			if err != nil {
				return err
			}
			if rev != v.Revision {
				return conflict
			}
			_, err = tx.Exec(q, `INSERT INTO notification_templates(kind,channel,language,title,body,revision,updated) VALUES($1,$2,$3,$4,$5,$6,$7)
 ON CONFLICT(kind,channel,language) DO UPDATE SET title=excluded.title,body=excluded.body,revision=excluded.revision,updated=excluded.updated`, v.Kind, v.Channel, v.Language, v.Title, v.Body, rev+1, time.Now().Unix())
			if err != nil {
				return err
			}
			before, after := "v"+strconv.FormatInt(rev, 10), "v"+strconv.FormatInt(rev+1, 10)
			changed = append(changed, path+" "+before+" → "+after)
			diffs = append(diffs, auditChange{path, before, after})
		}
		return auditChanges(q, tx, kind, strings.Join(changed, " · "), diffs...)
	})
}

var noticeExamples = map[string]string{
	"revision": "12", "headline": "更新与维护安排", "reason": "安装失败率达到暂停阈值",
	"order_no": "202612230012", "amount": "¥18.00", "remaining_traffic": "5 GB", "remaining_days": "3", "expire_date": "2027-01-01", "plan_name": "青铜", "coupon_name": "续费优惠券", "line_name": "新加坡", "server_name": "新加坡 01", "resource_name": "测试服务器", "value": "95%", "metric": "CPU", "count": "2", "minutes": "3",
	"campaign_name": "新年活动", "date": "2026-12-23", "new_users": "20", "orders": "12", "payers": "10", "refunds": "¥0.00", "traffic": "67 GB", "tickets": "2", "summary": "新增 20 人，支付 12 笔", "subject": "维护预告", "detail": "本周五进行维护。", "version": "1.2.3", "platform": "Android",
}

func (s *Server) channelSummary(q *request) (any, error) {
	var v struct {
		Channel     string
		From, Until int64
	}
	if q.decode(&v) != nil || v.From < 0 || v.Until <= v.From || v.Until-v.From > 26*3600 || !slices.Contains(noticeChannels, v.Channel) {
		return nil, bad
	}
	return projection(q, s.DB, `WITH sample AS (
 SELECT d.state,d.updated,coalesce(e.fields->>'preview'='yes',false) AS test
 FROM notification_deliveries d JOIN notification_messages m ON m.id=d.message_id JOIN notification_events e ON e.id=m.event_id
 WHERE d.channel=$1 AND d.updated>=$2 AND d.updated<$3
 ) SELECT test,count(*) total,count(*) FILTER(WHERE state='accepted') accepted,
 count(*) FILTER(WHERE state='failed') failed,count(*) FILTER(WHERE state='unknown') unknown_count,
 count(*) FILTER(WHERE state='skipped') skipped,max(updated) updated FROM sample GROUP BY test ORDER BY test`, v.Channel, v.From, v.Until)
}

func (s *Server) testNotice(q *request) (any, error) {
	var v struct {
		Kind      string
		Revision  int64
		Confirmed bool
	}
	if q.decode(&v) != nil || !v.Confirmed {
		return nil, bad
	}
	spec, ok := noticeCatalog[v.Kind]
	if !ok {
		return nil, bad
	}
	var uid string
	if s.DB.QueryRow(q, "SELECT account_id FROM staff WHERE id=$1", q.staff.ID).Scan(&uid) != nil {
		return nil, forbidden
	}
	if ok, _ := noticeAllowed(q, s.DB, uid, spec.Audience); !ok {
		return nil, forbidden
	}
	r, rev, err := readNoticeRule(q, s.DB, v.Kind)
	if err != nil {
		return nil, err
	}
	if !r.Enabled || v.Revision != rev || len(r.Members) > 0 && !slices.Contains(r.Members, uid) {
		return nil, conflict
	}
	fields := map[string]string{"preview": "yes"}
	for _, k := range spec.Fields {
		fields[k] = noticeExamples[k]
	}
	now := time.Now().Unix()
	result, err := s.DB.Exec(q, `INSERT INTO notification_events(kind,ref,target,fields,created,due) VALUES($1,$2,$3,$4,$5,$5) ON CONFLICT DO NOTHING`, v.Kind, "preview/"+strconv.FormatInt(now/60, 10), uid, fields, now)
	if err != nil {
		return nil, err
	}
	if result.RowsAffected() != 1 {
		return nil, conflict
	}
	return true, nil
}

var noticeFilter = map[string]filterColumn{
	"delivery":   {"d.id", "number"},
	"article_no": {"SELECT art.ann_no FROM articles art WHERE m.ann_round IS NOT NULL AND art.id=m.resource", "number"},
	"article":    {"CASE WHEN m.ann_round IS NOT NULL THEN m.resource ELSE '' END", "text"},
	"event":      {"e.id", "number"},
	"kind":       {"e.kind", "choice"}, "audience": {"m.audience", "choice"}, "channel": {"d.channel", "choice"},
	"test": {"coalesce(e.fields->>'preview'='yes',false)", "bool"}, "state": {"d.state", "choice"}, "member": {"a.member_no", "number"}, "date": {"d.updated", "date"}, "code": {"d.code", "text"},
}

func (s *Server) noticeHistory(q *request) (any, error) {
	var v struct {
		Grouped    bool
		RecordType string `json:"record_type"`
		Event      int64
		Before     int64
		Conditions []filterCondition
		ID         int64
	}
	if q.decode(&v) != nil || v.Before < 0 || v.ID < 0 || v.Event < 0 || v.Grouped && (v.Event != 0 || v.ID != 0) {
		return nil, bad
	}
	where, args, err := filterSQL(noticeFilter, v.Conditions, []any{v.Before, v.ID, v.Event})
	if err != nil {
		return nil, err
	}
	// The scope is independent of the administrator's twenty optional filter conditions.
	switch v.RecordType {
	case "", "all":
	case "business":
		where += " AND NOT coalesce(e.fields->>'preview'='yes',false)"
	case "tests":
		where += " AND coalesce(e.fields->>'preview'='yes',false)"
	default:
		return nil, bad
	}
	if v.Grouped {
		return projection(q, s.DB, `SELECT max(d.id) id,max(e.id) event,e.kind,max(m.audience) audience,
count(*) deliveries,count(DISTINCT m.id) recipients,count(DISTINCT m.id) FILTER(WHERE m.read_at>0) readers,
count(*) FILTER(WHERE d.state='accepted') accepted,count(*) FILTER(WHERE d.state='failed') failed,count(*) FILTER(WHERE d.state='unknown') unknown_count,count(*) FILTER(WHERE d.state='skipped') skipped,
array_agg(DISTINCT d.channel ORDER BY d.channel) channels,max(d.updated) updated,bool_or(coalesce(e.fields->>'preview'='yes',false)) AS test
FROM notification_deliveries d JOIN notification_messages m ON m.id=d.message_id JOIN notification_events e ON e.id=m.event_id LEFT JOIN accounts a ON a.id=m.recipient
WHERE $2::bigint=0 AND $3::bigint=0 `+where+`
GROUP BY e.kind,coalesce(e.fields->>'preview'='yes',false),CASE WHEN m.ann_round IS NOT NULL THEN 'ann/'||e.ref ELSE e.id::text END
HAVING ($1::bigint=0 OR max(d.id)<$1) ORDER BY max(d.id) DESC LIMIT 51`, args...)
	}
	return projection(q, s.DB, `SELECT d.id,e.id AS event,d.channel,d.state,d.attempts,d.code,d.updated,d.due,m.created,m.audience,e.kind,
 CASE WHEN a.member_no IS NOT NULL THEN concat('用户 #',a.member_no) WHEN m.recipient LIKE 'group:%' THEN concat('Telegram #',substring(m.recipient,7)) ELSE '历史账号' END AS recipient,
 m.received,m.read_at AS read,COALESCE(e.fields->>'preview'='yes',false) AS test,
 CASE WHEN $2::bigint>0 THEN m.title END AS title,CASE WHEN $2::bigint>0 THEN m.body END AS body,
 CASE WHEN $2::bigint>0 THEN (SELECT coalesce(jsonb_agg(jsonb_build_object('attempt',t.attempt,'started',t.started,'finished',t.finished,'state',t.state,'code',t.code) ORDER BY t.attempt),'[]')
 FROM notification_attempts t WHERE t.delivery_id=d.id) END AS history
 FROM notification_deliveries d JOIN notification_messages m ON m.id=d.message_id JOIN notification_events e ON e.id=m.event_id LEFT JOIN accounts a ON a.id=m.recipient
 WHERE ($1::bigint=0 OR d.id<$1) AND ($2::bigint=0 OR d.id=$2) AND ($3::bigint=0 OR e.id=$3 OR (m.ann_round IS NOT NULL AND EXISTS(SELECT 1 FROM notification_events src WHERE src.id=$3 AND src.kind=e.kind AND src.ref=e.ref))) `+where+" ORDER BY d.id DESC LIMIT 51", args...)
}
func (s *Server) retryNoticeDelivery(q *request) (any, error) {
	var v struct {
		ID        int64
		Confirmed bool
		Attempts  int
	}
	if q.decode(&v) != nil || v.ID < 1 || !v.Confirmed {
		return nil, bad
	}
	now := time.Now().Unix()
	// Serialize manual retries for the same message across admin sessions.
	// Do not restart a priority chain that already advanced to another channel.
	return true, pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(q, `SELECT m.id FROM notification_messages m JOIN notification_deliveries d ON d.message_id=m.id WHERE d.id=$1 FOR UPDATE OF m`, v.ID); err != nil {
			return err
		}
		result, err := tx.Exec(q, `UPDATE notification_deliveries d SET state='queued',code='MANUAL',due=$2,updated=$2,retries=retries+1
  FROM notification_messages m JOIN notification_events e ON e.id=m.event_id
  WHERE d.id=$1 AND d.attempts=$3 AND d.message_id=m.id AND e.created>$2::bigint-86400 AND d.state IN ('failed','unknown') AND d.channel<>'inbox'
  AND (d.mode<>'unread' OR m.read_at=0)
  AND (d.mode='parallel' OR NOT EXISTS(SELECT FROM notification_deliveries x WHERE x.message_id=d.message_id AND x.channel<>'inbox' AND x.id<>d.id
    AND (x.state IN ('unknown','sending','queued') OR (d.mode='priority' AND x.state='accepted'))))`, v.ID, now, v.Attempts)
		if err != nil {
			return err
		}
		if result.RowsAffected() != 1 {
			return conflict
		}
		return nil
	})
}
