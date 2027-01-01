package control

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"fastcat.local/platform/internal/clouddesk"
	"fastcat.local/platform/internal/mobilepush"
	"github.com/jackc/pgx/v5"
)

type noticeJob struct {
	local                                                                    bool
	id, mid, created, read                                                   int64
	attempt, retries                                                         int
	lease, channel, endpoint, mode, uid, audience, language, kind, code, tag string
	fields                                                                   map[string]string
}
type noticeResult struct {
	state, code string
	wait        int64
}

func skipNotice(code string) noticeResult  { return noticeResult{"skipped", code, 0} }
func retryNotice(code string) noticeResult { return noticeResult{"queued", code, 0} }
func failNotice(code string) noticeResult  { return noticeResult{"failed", code, 0} }
func acceptedNotice() noticeResult         { return noticeResult{"accepted", "PROVIDER_ACCEPTED", 0} }

// Claim at most one channel destination. A priority rule moves on only after
// all endpoints of the preceding channel have definitively failed/skipped.
func (s *Server) claimNotice(ctx context.Context, now int64, endpoint, channel string) (j noticeJob, err error) {
	j.lease = id()
	err = pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		var prev string
		err := tx.QueryRow(ctx, `SELECT d.id,d.message_id,d.channel,d.endpoint,d.mode,d.attempts,d.retries,d.state,d.code,
 m.recipient,m.audience,m.language,e.created,m.read_at,e.kind,e.fields,d.address_tag
 FROM notification_deliveries d JOIN notification_messages m ON m.id=d.message_id JOIN notification_events e ON e.id=m.event_id
 WHERE ($3::text='' OR d.channel=$3) AND d.state IN ('queued','sending') AND d.due<=$1 AND (($2::text='' AND (d.endpoint NOT LIKE 'local/%' OR d.due<=$1-120)) OR ($2<>'' AND d.endpoint=$2)) AND
 (d.mode='parallel' OR NOT EXISTS(SELECT FROM notification_deliveries x WHERE x.message_id=d.message_id AND x.channel<>'inbox'
 AND x.position<d.position AND x.state IN ('queued','sending')))
 ORDER BY d.due,d.id FOR UPDATE OF d SKIP LOCKED LIMIT 1`, now, endpoint, channel).Scan(&j.id, &j.mid, &j.channel, &j.endpoint, &j.mode, &j.attempt, &j.retries, &prev, &j.code, &j.uid, &j.audience, &j.language, &j.created, &j.read, &j.kind, &j.fields, &j.tag)
		if err != nil {
			return err
		}
		if prev == "sending" {
			// Retrying an indeterminate SMTP/Telegram send could duplicate a message.
			// An expired preflight lease, on the other hand, is safe to replay.
			if _, err = tx.Exec(ctx, `UPDATE notification_attempts SET state='unknown',code='LEASE_EXPIRED',finished=$2 WHERE delivery_id=$1 AND finished=0`, j.id, now); err != nil {
				return err
			}
			if j.code == "IN_FLIGHT" {
				_, err = tx.Exec(ctx, `UPDATE notification_deliveries SET state='unknown',code='CHECK_PROVIDER',updated=$2,lease='' WHERE id=$1`, j.id, now)
				j.id = 0
				return err
			}
		}
		j.attempt++
		if _, err = tx.Exec(ctx, `UPDATE notification_deliveries SET state='sending',lease=$2,due=$3,attempts=$4,code='PREFLIGHT',updated=$5 WHERE id=$1`, j.id, j.lease, now+120, j.attempt, now); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO notification_attempts(delivery_id,attempt,started,state) VALUES($1,$2,$3,'sending')`, j.id, j.attempt, now)
		return err
	})
	return
}
func (s *Server) deliverNotice(ctx context.Context, now int64) (bool, error) {
	return s.deliverNoticeChannel(ctx, now, "")
}
func (s *Server) deliverNoticeChannel(ctx context.Context, now int64, channel string) (bool, error) {
	j, err := s.claimNotice(ctx, now, "", channel)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil || j.id == 0 {
		return true, err
	}
	_, err = s.dispatchNotice(ctx, j, now)
	return true, err
}
func (s *Server) dispatchNotice(ctx context.Context, j noticeJob, now int64) (noticeResult, error) {
	send, cancel := context.WithTimeout(ctx, 35*time.Second)
	res := s.sendNotice(send, j, now)
	cancel()
	if res.state == "queued" {
		if j.attempt >= 5*(1+j.retries) {
			res.state = "failed"
		} else {
			res.wait = max(res.wait, 5<<min(j.attempt-1, 6))
		}
	}
	if res.state == "deferred" {
		res.state = "queued"
	}
	finish, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer stop()
	err := pgx.BeginFunc(finish, s.DB, func(tx pgx.Tx) error {
		result, err := tx.Exec(finish, `UPDATE notification_deliveries SET state=$3,code=$4,due=$5,updated=$6,lease='' WHERE id=$1 AND lease=$2 AND state='sending'`, j.id, j.lease, res.state, res.code, now+res.wait, now)
		if err != nil || result.RowsAffected() == 0 {
			return err
		}
		_, err = tx.Exec(finish, `UPDATE notification_attempts SET state=$3,code=$4,finished=$5 WHERE delivery_id=$1 AND attempt=$2`, j.id, j.attempt, res.state, res.code, now)
		return err
	})
	return res, err
}

func (s *Server) sendNotice(ctx context.Context, j noticeJob, now int64) noticeResult {
	if now-j.created >= 86400 {
		return skipNotice("EXPIRED")
	}
	rule, _, err := readNoticeRule(ctx, s.DB, j.kind)
	if err != nil {
		return retryNotice("DB")
	}
	if !rule.Enabled || !isAnn(j.kind, j.fields) && !slices.Contains(rule.Channels, j.channel) {
		return skipNotice("DISABLED")
	}
	group := strings.HasPrefix(j.uid, "group:")
	if group {
		id, err := strconv.ParseInt(j.endpoint, 10, 64)
		if j.channel != "telegram" || j.audience != "admin" || err != nil || !slices.Contains(rule.Groups, id) {
			return skipNotice("REVOKED")
		}
	} else {
		ok, err := noticeAllowed(ctx, s.DB, j.uid, j.audience)
		if err != nil {
			return retryNotice("DB")
		}
		if !ok || len(rule.Members) > 0 && !slices.Contains(rule.Members, j.uid) {
			return skipNotice("REVOKED")
		}
	}
	if ok, err := freshIncident(ctx, s.DB, j.kind, j.uid, j.fields); err != nil {
		return retryNotice("DB")
	} else if !ok {
		return skipNotice("INCIDENT_CLOSED")
	}
	if ok, err := freshConversation(ctx, s.DB, j.kind, j.uid, j.fields, now); err != nil {
		return retryNotice("DB")
	} else if !ok {
		return skipNotice("CONVERSATION_CHANGED")
	}
	if ok, err := s.businessFresh(ctx, j, now); err != nil {
		return retryNotice("DB")
	} else if !ok {
		return skipNotice("STALE_EVENT")
	}
	if ok, err := userNoticeFresh(ctx, s.DB, j.kind, j.uid, j.fields, now); err != nil {
		return retryNotice("DB")
	} else if !ok {
		return skipNotice("STALE_EVENT")
	}
	if j.kind == "client.update" && j.channel == "push" {
		ep, err := releaseEndpoints(ctx, s.DB, j.fields, j.uid, now)
		if err != nil {
			return retryNotice("DB")
		}
		if !slices.Contains(ep, j.endpoint) {
			return skipNotice("STALE_EVENT")
		}
	}
	prefs, _, err := noticePrefs(ctx, s.DB, preferenceOwner(j.uid, j.audience))
	if err != nil {
		return retryNotice("DB")
	}
	if slices.Contains(prefs.Disabled, j.channel) || slices.Contains(prefs.Muted, j.kind) {
		return skipNotice("MUTED")
	}
	if isAnn(j.kind, j.fields) {
		var skip string
		rule, skip, err = s.annDeliveryCheck(ctx, j, now, rule, prefs)
		if err != nil {
			return retryNotice("DB")
		}
		if skip != "" {
			return skipNotice(skip)
		}
	}
	if due := noticeDue(now, rule, prefs); due > now {
		return noticeResult{"deferred", "QUIET_HOURS", due - now}
	}
	if (j.mode == "unread" || j.mode == "priority" && j.audience == "user") && j.read > 0 {
		return skipNotice("READ")
	}
	if j.mode != "parallel" {
		var unknown bool
		var last int64
		err := s.DB.QueryRow(ctx, `SELECT coalesce(bool_or(state='unknown'),false),coalesce(max(updated) FILTER(WHERE state='accepted'),0)
    FROM notification_deliveries WHERE message_id=$1 AND channel NOT IN ('inbox',$2) AND state IN ('accepted','unknown')`, j.mid, j.channel).Scan(&unknown, &last)
		if err != nil {
			return retryNotice("DB")
		}
		if unknown || j.mode == "priority" && last > 0 {
			return skipNotice("FALLBACK_NOT_NEEDED")
		}
		if j.mode == "unread" && last > 0 && now < last+rule.Delay {
			return noticeResult{"deferred", "WAIT_READ", last + rule.Delay - now}
		}
	}
	var n noticeText
	if j.channel != "push" {
		n, _, err = noticeTemplate(ctx, s.DB, j.kind, j.channel, j.language)
		if err != nil {
			return retryNotice("DB")
		}
		n = fillNotice(n, noticeCatalog[j.kind], j.fields)
	}
	if j.mode == "unread" || j.mode == "priority" && j.audience == "user" || isAnn(j.kind, j.fields) {
		var read bool
		if err := s.DB.QueryRow(ctx, "SELECT read_at>0 FROM notification_messages WHERE id=$1", j.mid).Scan(&read); err != nil {
			return retryNotice("DB")
		}
		if read {
			return skipNotice("READ")
		}
	}
	if strings.HasPrefix(j.endpoint, "local/") {
		if !j.local {
			return skipNotice("CLIENT_OFFLINE")
		}
		if j.read > 0 {
			return skipNotice("READ")
		}
		return noticeResult{"accepted", "CLIENT_FETCHED", 0}
	}
	switch j.channel {
	case "mail":
		if !s.mailEnabled(ctx, s.DB) {
			return skipNotice("UNCONFIGURED")
		}
		to, tag, err := s.mailTarget(ctx, s.DB, j.uid)
		if err != nil {
			return retryNotice("DB")
		}
		if to == "" || tag != j.tag {
			return skipNotice("ADDRESS_CHANGED")
		}
		if !s.markTransmitting(ctx, j) {
			return retryNotice("LEASE")
		}
		if err := s.sendMail(ctx, "notice-"+strconv.FormatInt(j.id, 10), map[string]string{"purpose": "notification", "recipient": to, "subject": n.Title, "text": n.Body}); err != nil {
			if ctx.Err() != nil || errors.Is(err, errMailUnconfirmed) {
				return noticeResult{"unknown", "CHECK_PROVIDER", 0}
			}
			return retryNotice("MAIL_ERROR")
		}
		return acceptedNotice()
	case "telegram":
		return s.noticeTelegram(ctx, j, n)
	case "push":
		return s.noticePush(ctx, j, now, prefs)
	}
	return skipNotice("CHANNEL")
}

// Both delivery queues replace the same launcher badge. Count the visible
// inbox and the conversation in one snapshot, without counting chat links twice.
// Registrations have a device ID, while queued jobs identify a push binding.
func (s *Server) memberDeviceUnread(ctx context.Context, uid, binding, device string, now int64) (inbox, chat int, err error) {
	err = s.DB.QueryRow(ctx, `SELECT
 (SELECT count(*) FROM notification_messages WHERE recipient=$1 AND audience='user' AND visible AND `+inboxOnly+` AND read_at=0 AND
   ann_inbox(recipient,coalesce((SELECT s.device_id FROM sessions s JOIN push_devices p ON p.session_digest=s.digest WHERE p.binding=$2),$3),resource,ann_round,$4)),
 (SELECT count(*) FROM support_threads t JOIN support_messages m ON m.thread_id=t.id
   WHERE t.account_id=$1 AND m.from_staff AND m.seq>t.member_seen)`, uid, binding, device, now).Scan(&inbox, &chat)
	return
}

// Staff devices show the desk inbox plus mine_unread for active, assigned
// conversations. Never include a personal inbox or the shared waiting queue.
func (s *Server) staffDeviceUnread(ctx context.Context, uid, binding string, now int64) (int, error) {
	var count int
	err := s.DB.QueryRow(ctx, `WITH seat AS (
 SELECT s.* FROM (`+staffNoticeAccess+`) s JOIN push_devices d ON d.owner=s.id
 WHERE d.binding=$1 AND d.enabled AND d.channel='staff_apns' AND s.account_id=$2
 ) SELECT
 (SELECT count(*) FROM notification_messages m JOIN seat s ON m.recipient=s.account_id
  WHERE m.visible AND m.read_at=0 AND `+staffInboxOnly+` AND ((s.admin AND m.audience='admin') OR (s.support AND m.audience='support'))
    AND ann_inbox(m.recipient,'',m.resource,m.ann_round,$3)) +
 (SELECT count(*) FROM support_threads t JOIN seat s ON s.id=t.assigned
  JOIN support_messages m ON m.thread_id=t.id AND m.round_no=t.round_no LEFT JOIN accounts a ON t.account_id=a.id
  WHERE NOT t.closed AND NOT m.from_staff AND m.seq>t.staff_seen AND t.latest>0
    AND ((t.account_id IS NULL AND t.guest_until>$3) OR (a.id IS NOT NULL AND NOT a.suspended AND a.closed_at=0)))`, binding, uid, now).Scan(&count)
	return count, err
}

func (s *Server) noticePush(ctx context.Context, j noticeJob, now int64, prefs noticePreferences) noticeResult {
	var sealed []byte
	var channel string
	var m mobilepush.Message
	var preview bool
	err := s.DB.QueryRow(ctx, `SELECT d.channel,d.sealed,d.environment,d.language,d.platform,d.chat_preview FROM push_devices d WHERE d.binding=$1 AND d.enabled
 AND d.last_seen>$4::bigint-2592000 AND (
 ($3='user' AND d.channel<>'staff_apns' AND (d.owner=$2 OR EXISTS(SELECT FROM support_threads t WHERE t.id=d.owner AND t.account_id=$2))
 AND (EXISTS(SELECT FROM sessions x JOIN devices u ON u.id=x.device_id WHERE u.account_id=$2 AND x.digest=d.session_digest AND x.expires>$4 AND NOT x.revoked AND NOT u.revoked)
 OR EXISTS(SELECT FROM web_sessions w WHERE w.account_id=$2 AND w.digest=d.session_digest AND w.expires>$4)))
 OR ($3<>'user' AND d.channel='staff_apns' AND EXISTS(SELECT FROM staff s JOIN staff_sessions x ON x.staff_id=s.id
 WHERE s.account_id=$2 AND s.id=d.owner AND s.enabled AND x.digest=d.session_digest AND x.expires>$4)))`, j.endpoint, j.uid, j.audience, now).Scan(&channel, &sealed, &m.Environment, &m.Language, &m.Platform, &preview)
	if errors.Is(err, pgx.ErrNoRows) {
		return skipNotice("STALE_DEVICE")
	}
	if err != nil {
		return retryNotice("DB")
	}
	v, c, err := s.pushChannel(ctx, channel)
	if err != nil {
		return retryNotice("CONFIG")
	}
	if !v.Configured || !v.Enabled {
		return skipNotice("UNCONFIGURED")
	}
	token, err := s.pushCipher().Open(nil, nil, sealed, []byte("device/"+j.endpoint))
	if err != nil {
		return failNotice("INVALID_BINDING")
	}
	m.Token = string(token)
	m.ID = strconv.FormatInt(j.mid, 10)
	m.Thread = "notifications"
	m.Support = supportSoundKind(j.kind)
	m.Silent = !prefs.audible(j.kind)
	// Never copy rendered inbox text or account fields. A real conversation
	// may opt into a separate, redacted APNs alert at the point of delivery.
	m.Notice = "有一条新消息"
	if m.Language == "en" {
		m.Notice = "You have a new message"
	}
	if channel == mobilepush.StaffAPNs {
		m.Unread, err = s.staffDeviceUnread(ctx, j.uid, j.endpoint, now)
	} else {
		var inbox, chat int
		inbox, chat, err = s.memberDeviceUnread(ctx, j.uid, j.endpoint, "", now)
		m.Unread = inbox + chat
	}
	if err != nil {
		return retryNotice("DB")
	}
	if preview && m.Support && j.fields["preview"] != "yes" {
		// A notification ID and a chat sequence refer to different tables.
		if seq, parseErr := strconv.ParseInt(j.fields["seq"], 10, 64); parseErr == nil && seq > 0 {
			m.Chat, err = s.chatPushAlert(ctx, j.endpoint, j.fields["resource"], seq, now, m.Language)
			if err != nil {
				return retryNotice("DB")
			}
		}
	}
	if !s.markTransmitting(ctx, j) {
		return retryNotice("LEASE")
	}
	res := s.Push.Send(ctx, channel, c, m)
	if res.Unconfirmed {
		return noticeResult{"unknown", "CHECK_PROVIDER", 0}
	}
	if res.Accepted {
		return acceptedNotice()
	}
	if res.Retire {
		_, _ = s.DB.Exec(ctx, "UPDATE push_devices SET enabled=false WHERE binding=$1", j.endpoint)
	}
	if res.Permanent || res.Retire {
		return failNotice("PUSH_REJECTED")
	}
	return noticeResult{"queued", "PUSH_ERROR", int64(res.RetryAfter)}
}
func (s *Server) telegramBot(ctx context.Context, id int64) (clouddesk.TelegramChannel, error) {
	channels, err := clouddesk.TelegramChannels(ctx, s.DB, s.Key.Seed(), id)
	if err != nil {
		return clouddesk.TelegramChannel{}, err
	}
	for _, ch := range channels {
		if ch.ID == id && ch.Enabled && ch.Token != "" {
			return ch, nil
		}
	}
	return clouddesk.TelegramChannel{}, pgx.ErrNoRows
}
func (s *Server) telegramAPI(ctx context.Context, ch clouddesk.TelegramChannel, method string, payload any, out any) noticeResult {
	raw, err := json.Marshal(payload)
	if err != nil {
		return failNotice("BAD_PAYLOAD")
	}
	req, err := http.NewRequestWithContext(ctx, "POST", "https://api.telegram.org/bot"+ch.Token+"/"+method, bytes.NewReader(raw))
	if err != nil {
		return failNotice("BAD_CONFIG")
	}
	req.Header.Set("Content-Type", "application/json")
	c := http.Client{Transport: s.TelegramTransport, Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := c.Do(req)
	if err != nil {
		return noticeResult{"unknown", "CHECK_PROVIDER", 0}
	}
	defer res.Body.Close()
	var v struct {
		OK         bool            `json:"ok"`
		Result     json.RawMessage `json:"result"`
		Parameters struct {
			RetryAfter int64 `json:"retry_after"`
		} `json:"parameters"`
	}
	err = json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&v)
	if res.StatusCode == 429 {
		return noticeResult{"queued", "RATE_LIMIT", min(86400, max(15, v.Parameters.RetryAfter))}
	}
	if res.StatusCode >= 500 {
		return retryNotice("BOT_UNAVAILABLE")
	}
	if res.StatusCode == 200 && err != nil {
		return noticeResult{"unknown", "CHECK_PROVIDER", 0}
	}
	if res.StatusCode != 200 || err != nil || !v.OK {
		return failNotice("BOT_REJECTED")
	}
	if out != nil && json.Unmarshal(v.Result, out) != nil {
		return failNotice("BOT_RESPONSE")
	}
	return acceptedNotice()
}
func (s *Server) noticeTelegram(ctx context.Context, j noticeJob, n noticeText) noticeResult {
	raw, when, _ := strings.Cut(j.endpoint, "/")
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return skipNotice("NOT_BOUND")
	}
	bot, err := s.telegramBot(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return skipNotice("UNCONFIGURED")
	}
	if err != nil {
		return retryNotice("CONFIG")
	}
	if !strings.HasPrefix(j.uid, "group:") {
		var chat string
		if s.DB.QueryRow(ctx, "SELECT a.chat FROM notification_bindings a JOIN notification_service_bot b USING(bot,identity_id) WHERE account_id=$1 AND a.bot=$2 AND linked::text=$3 AND b.identity_id::text=$4", j.uid, id, when, strings.SplitN(bot.Token, ":", 2)[0]).Scan(&chat) != nil {
			return skipNotice("NOT_BOUND")
		}
		if s.noticeTarget("telegram", chat) != j.tag {
			return skipNotice("ADDRESS_CHANGED")
		}
		bot.Chat, bot.Topic = chat, 0
	} else if s.noticeGroupKey(bot) != j.tag {
		return skipNotice("ADDRESS_CHANGED")
	}
	payload := map[string]any{"chat_id": bot.Chat, "text": n.Title + "\n" + n.Body, "disable_web_page_preview": true}
	if bot.Topic > 0 {
		payload["message_thread_id"] = bot.Topic
	}
	if !s.markTransmitting(ctx, j) {
		return retryNotice("LEASE")
	}
	return s.telegramAPI(ctx, bot, "sendMessage", payload, nil)
}
