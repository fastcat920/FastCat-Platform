package control

import (
	"context"
	"errors"
	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
	"slices"
	"time"
)

func recentNotice(ctx context.Context, tx pgx.Tx, e noticeEvent, uid string, since int64) (bool, error) {
	var recent bool
	err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM notification_messages m JOIN notification_events e ON m.event_id=e.id
 WHERE m.recipient=$1 AND e.kind=$2 AND e.processed>$3 AND (e.kind NOT IN ('desk.new','desk.message','support.reply') OR (m.read_at=0 AND m.visible)) AND NOT e.fields?'preview' AND COALESCE(e.fields->>'resource','')=$4)`, uid, e.Kind, since, e.Fields["resource"]).Scan(&recent)

	return recent, err
}
func noticeBindings(ctx context.Context, tx pgx.Tx, uid, audience string, now int64, mode string) ([]string, error) {
	rows, err := tx.Query(ctx, `SELECT endpoint FROM (SELECT binding AS endpoint,last_seen,platform FROM push_devices d WHERE enabled AND last_seen>$3::bigint-2592000 AND (
 ($2='user' AND channel<>'staff_apns' AND (d.owner=$1 OR EXISTS(SELECT FROM support_threads t WHERE t.id=d.owner AND t.account_id=$1))) OR
 ($2<>'user' AND channel='staff_apns' AND EXISTS(SELECT FROM staff s WHERE d.owner=s.id AND s.account_id=$1))) UNION ALL SELECT endpoint,last_seen,'' AS platform FROM notification_clients WHERE $2='user' AND account_id=$1 AND last_seen>$3-90) devices ORDER BY (platform='tvos'),last_seen DESC,(platform IN ('ios','android')) DESC,endpoint LIMIT CASE WHEN $2='user' AND $4::text<>'parallel' THEN 1 END`, uid, audience, now, mode)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}
func noticeChannelDue(now int64, r noticeRule, p noticePreferences, pos int, visible bool) int64 {
	if r.Mode == "unread" && (visible || pos > 1) {
		return noticeDue(now+int64(pos)*r.Delay, r, p)
	}

	return noticeDue(now, r, p)
}
func boundTelegram(ctx context.Context, tx pgx.Tx, uid string) (int64, int64, string, error) {
	var bot, linked int64
	var chat string
	err := tx.QueryRow(ctx, "SELECT a.bot,a.linked,a.chat FROM notification_bindings a JOIN notification_service_bot b USING(bot,identity_id) WHERE a.account_id=$1", uid).Scan(&bot, &linked, &chat)

	return bot, linked, chat, err
}

type simulatedRoute struct {
	Channel   string `json:"channel"`
	Count     int    `json:"count"`
	Due       int64  `json:"due"`
	Reason    string `json:"reason,omitempty"`
	Condition string `json:"condition,omitempty"`
}
type noticePlan struct {
	Member     int64            `json:"member"`
	Reason     string           `json:"reason,omitempty"`
	Mode       string           `json:"mode"`
	Channels   []simulatedRoute `json:"channels"`
	Groups     int              `json:"groups"`
	GroupTotal int              `json:"group_total"`
}

// Plan a hypothetical fresh event. Never enqueue one or claim a reminder.
// The real sender still rechecks the triggering business record at delivery.
func (s *Server) noticeSimulation(q *request) (any, error) {
	var v struct {
		Kind             string
		Revision, Member int64
		Resource         string
	}
	if q.decode(&v) != nil || v.Member < 0 || len(v.Resource) > 128 {
		return nil, bad
	}
	spec, ok := noticeCatalog[v.Kind]
	if !ok {
		return nil, bad
	}
	out := noticePlan{Channels: []simulatedRoute{}}
	err := pgx.BeginTxFunc(q, s.DB, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		r, rev, e := readNoticeRule(q, tx, v.Kind)
		if e != nil {
			return e
		}
		if rev != v.Revision {
			return conflict
		}
		out.Mode = r.Mode
		if !r.Enabled {
			out.Reason = "通知规则已停用"
			return nil
		}
		var uid string
		e = tx.QueryRow(q, `SELECT id,member_no FROM accounts WHERE member_no=$1 OR ($1::bigint=0 AND id=(SELECT account_id FROM staff WHERE id=$2))`, v.Member, q.staff.ID).Scan(&uid, &out.Member)
		if errors.Is(e, pgx.ErrNoRows) {
			return api.Error{Code: "unknown_account"}
		}
		if e != nil {
			return e
		}
		now := time.Now().Unix()
		event := noticeEvent{Kind: v.Kind, Fields: map[string]string{"resource": v.Resource}}
		if spec.Audience == "admin" && slices.Contains(r.Channels, "telegram") {
			routes, e := s.groupRoutes(q, tx, event, r.Groups)
			if e != nil {
				return e
			}
			out.Groups = len(routes)
			out.GroupTotal = len(r.Groups)
		}
		allowed, e := noticeAllowed(q, tx, uid, spec.Audience)
		if e != nil {
			return e
		}
		if !allowed {
			out.Reason = "账号已停用或不具备接收身份"
			return nil
		}
		if len(r.Members) > 0 && !slices.Contains(r.Members, uid) {
			out.Reason = "不在规则指定的接收人内"
			return nil
		}
		p, _, e := noticePrefs(q, tx, preferenceOwner(uid, spec.Audience))
		if e != nil {
			return e
		}
		if slices.Contains(p.Muted, v.Kind) {
			if retainServiceRecord(v.Kind) && slices.Contains(r.Channels, "inbox") {
				r.Channels = []string{"inbox"}
			} else {
				out.Reason = "接收人已关闭此类通知"
				return nil
			}
		}
		if r.Cooldown > 0 {
			recent, e := recentNotice(q, tx, event, uid, now-r.Cooldown)
			if e != nil {
				return e
			}
			if recent {
				out.Reason = "同类事件仍在去重时段内"
				return nil
			}
		}
		visible := slices.Contains(r.Channels, "inbox") && !slices.Contains(p.Disabled, "inbox")
		pos := 0
		for _, channel := range r.Channels {
			c := simulatedRoute{Channel: channel, Count: 1, Due: now}
			if slices.Contains(p.Disabled, channel) {
				c.Reason = "接收人已关闭此渠道"
			} else if channel != "inbox" {
				pos++
				c.Due = noticeChannelDue(now, r, p, pos, visible)
				if r.Mode == "unread" && (visible || pos > 1) {
					c.Condition = "仍未读时尝试"
				}
				if r.Mode == "priority" && pos > 1 {
					c.Condition = "前序外部渠道明确失败或跳过时尝试"
				}
				switch channel {
				case "mail":
					if !s.mailEnabled(q, tx) {
						c.Reason = "邮件渠道未启用"
					}
				case "telegram":
					_, _, _, e := boundTelegram(q, tx, uid)
					if errors.Is(e, pgx.ErrNoRows) {
						c.Reason = "未绑定有效 Telegram 账号"
					} else if e != nil {
						return e
					}
				case "push":
					endpoints, e := noticeBindings(q, tx, uid, spec.Audience, now, r.Mode)
					if e != nil {
						return e
					}
					c.Count = len(endpoints)
					if c.Count == 0 {
						c.Reason = "无可用设备，请登录客户端并授权通知"
					}
				}
			}
			if c.Reason != "" {
				c.Count = 0
				c.Due = 0
			}
			out.Channels = append(out.Channels, c)
		}
		return nil
	})
	return out, err
}
