package control

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/clouddesk"
	"github.com/jackc/pgx/v5"
)

func (s *Server) botRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /v1/admin/notifications/bot", s.wrap(s.botSettings, "admin"))
	m.HandleFunc("POST /v1/admin/notifications/bot", s.wrap(s.configureBot, "admin"))
	m.HandleFunc("GET /v1/account/telegram", s.wrap(s.telegramStatus, "user"))
	m.HandleFunc("POST /v1/account/telegram/link", s.wrap(s.startLink, "user"))
	m.HandleFunc("POST /v1/account/telegram/unlink", s.wrap(s.unlinkBot, "user"))
}

type serviceBot struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
	Revision int64  `json:"revision"`
	LastOK   int64  `json:"lastOk"`
	Issue    string `json:"issue"`
}

func (s *Server) botSettings(q *request) (any, error) {
	var c serviceBot
	err := s.DB.QueryRow(q, "SELECT bot,username,revision,last_ok,issue FROM notification_service_bot WHERE singleton").Scan(&c.ID, &c.Username, &c.Revision, &c.LastOK, &c.Issue)
	if err != nil {
		return nil, err
	}
	bots, err := clouddesk.TelegramChannels(q, s.DB, s.Key.Seed(), 0)
	return map[string]any{"current": c, "bots": bots}, err
}

var telegramName = regexp.MustCompile("^[a-zA-Z0-9_]{5,32}$")

func (s *Server) configureBot(q *request) (any, error) {
	var v struct {
		ID, Revision int64
		Confirmed    bool
	}
	if q.decode(&v) != nil || !v.Confirmed || v.ID < 0 || v.Revision < 0 {
		return nil, bad
	}
	var profile struct {
		ID       int64
		Username string
		IsBot    bool `json:"is_bot"`
	}
	if v.ID > 0 {
		ch, err := s.telegramBot(q, v.ID)
		if err != nil {
			return nil, bad
		}
		var webhook struct{ URL string }
		if res := s.telegramAPI(q, ch, "getWebhookInfo", struct{}{}, &webhook); res.state != "accepted" {
			return nil, api.Error{Code: "telegram_unavailable"}
		}
		if webhook.URL != "" {
			return nil, api.Error{Code: "telegram_webhook_active"}
		}
		if res := s.telegramAPI(q, ch, "getMe", struct{}{}, &profile); res.state != "accepted" || !profile.IsBot || !telegramName.MatchString(profile.Username) || !strings.HasPrefix(ch.Token, strconv.FormatInt(profile.ID, 10)+":") {
			return nil, api.Error{Code: "telegram_unavailable"}
		}
	}
	return true, pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		tag, err := tx.Exec(q, `UPDATE notification_service_bot SET bot=$1,username=$2,revision=revision+1,
 cursor_id=CASE WHEN bot=$1 AND identity_id=$4 THEN cursor_id ELSE 0 END,identity_id=$4,next_poll=0,last_ok=0,issue=''
 WHERE singleton AND revision=$3`, v.ID, profile.Username, v.Revision, profile.ID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return conflict
		}
		_, err = tx.Exec(q, "DELETE FROM notification_link_tokens")
		return err
	})
}
func (s *Server) telegramStatus(q *request) (any, error) {
	var ready, linked, active bool
	var username string
	err := s.DB.QueryRow(q, `SELECT b.bot>0 AND b.issue='',b.username,a.account_id IS NOT NULL,coalesce(a.bot=b.bot AND a.identity_id=b.identity_id,false)
 FROM notification_service_bot b LEFT JOIN notification_bindings a ON a.account_id=$1 WHERE b.singleton`, q.account).Scan(&ready, &username, &linked, &active)
	return map[string]any{"enabled": ready, "username": username, "linked": linked, "active": active && ready}, err
}
func (s *Server) startLink(q *request) (any, error) {
	var v struct{ Confirmed bool }
	if q.decode(&v) != nil || !v.Confirmed {
		return nil, bad
	}
	token := id()
	var username string
	until := time.Now().Unix() + 300
	err := s.DB.QueryRow(q, `WITH saved AS(
 INSERT INTO notification_link_tokens(digest,account_id,bot,expires,session_digest)
 SELECT $1,$2,b.bot,$3,$4 FROM notification_service_bot b WHERE b.singleton AND b.bot>0 AND b.issue=''
 AND NOT EXISTS(SELECT FROM notification_bindings WHERE account_id=$2)
 ON CONFLICT(account_id) DO UPDATE SET digest=excluded.digest,bot=excluded.bot,expires=excluded.expires,session_digest=excluded.session_digest
 RETURNING bot)
 SELECT b.username FROM saved s JOIN notification_service_bot b ON b.bot=s.bot`, api.Hash([]byte(token)), q.account, until, q.token).Scan(&username)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, conflict
	}
	if err != nil {
		return nil, err
	}
	return map[string]any{"url": "https://t.me/" + username + "?start=" + token, "expires": until}, nil
}
func (s *Server) unlinkBot(q *request) (any, error) {
	var v struct{ Confirmed bool }
	if q.decode(&v) != nil || !v.Confirmed {
		return nil, bad
	}
	return true, pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(q, "DELETE FROM notification_link_tokens WHERE account_id=$1", q.account); err != nil {
			return err
		}
		_, err := tx.Exec(q, "DELETE FROM notification_bindings WHERE account_id=$1", q.account)
		return err
	})
}

type telegramUpdate struct {
	ID      int64 `json:"update_id"`
	Message struct {
		Text string
		Date int64
		Chat struct {
			Type string
			ID   int64
		}
		From struct {
			ID  int64
			Bot bool `json:"is_bot"`
		}
	}
}

func (s *Server) botMessage(ctx context.Context, tx pgx.Tx, bot, identity int64, u telegramUpdate, now int64) (string, error) {
	m := u.Message
	if m.Chat.Type != "private" || m.Chat.ID <= 0 || m.From.ID != m.Chat.ID || m.From.Bot || m.Date < now-300 || m.Date > now+60 {
		return "", nil
	}
	chat := strconv.FormatInt(m.Chat.ID, 10)
	words := strings.Fields(m.Text)
	if len(words) == 0 {
		return "", nil
	}
	if words[0] == "/start" && len(words) == 2 && len(words[1]) == 48 {
		var uid string
		err := tx.QueryRow(ctx, `DELETE FROM notification_link_tokens l USING accounts a
 WHERE l.digest=$1 AND l.bot=$2 AND l.expires>$3 AND a.id=l.account_id AND NOT a.suspended AND a.closed_at=0 AND
 (EXISTS(SELECT FROM web_sessions w WHERE w.account_id=l.account_id AND w.digest=l.session_digest AND w.expires>$3)
 OR EXISTS(SELECT FROM staff_sessions x JOIN staff f ON x.staff_id=f.id WHERE x.digest=l.session_digest AND f.account_id=l.account_id AND x.expires>$3 AND f.enabled AND NOT f.pending_review)
 OR EXISTS(SELECT FROM sessions s JOIN devices d ON d.id=s.device_id WHERE s.digest=l.session_digest AND NOT s.revoked AND s.expires>$3 AND d.account_id=l.account_id AND NOT d.revoked))
 RETURNING l.account_id`, api.Hash([]byte(words[1])), bot, now).Scan(&uid)
		if errors.Is(err, pgx.ErrNoRows) {
			return "绑定链接已失效，请在登录后重新生成。", nil
		}
		if err != nil {
			return "", err
		}
		tag, err := tx.Exec(ctx, `INSERT INTO notification_bindings(account_id,bot,chat,linked,identity_id) VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, uid, bot, chat, time.Now().UnixMicro(), identity)
		if err != nil {
			return "", err
		}
		if tag.RowsAffected() != 1 {
			return "该账号或会话已有绑定，请先在个人设置中解绑。", nil
		}
		return "已绑定 FastCat。发送 /help 查看自助服务，/unbind 解除绑定。", nil
	}
	if len(words) == 1 && words[0] == "/unbind" {
		_, err := tx.Exec(ctx, "DELETE FROM notification_bindings WHERE bot=$1 AND chat=$2 AND identity_id=$3", bot, chat, identity)
		return "当前会话已解除绑定。", err
	}
	if len(words) != 1 || !strings.HasPrefix(words[0], "/") {
		return "发送 /help 查看个人服务。", nil
	}
	return botSelfService(ctx, tx, bot, identity, chat, words[0], now)
}

// Opt in only. Never replace a webhook or make the cloud alert bot consume
// inbound updates without explicit administrator selection.
func (s *Server) pollTelegram(ctx context.Context, now int64) error {
	var bot, identity, rev, cursor int64
	err := s.DB.QueryRow(ctx, `UPDATE notification_service_bot SET next_poll=$1::bigint+60
 WHERE singleton AND bot>0 AND next_poll<=$1 RETURNING bot,identity_id,revision,cursor_id`, now).Scan(&bot, &identity, &rev, &cursor)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	finish := func(code string, delay int64) error {
		_, err := s.DB.Exec(ctx, `UPDATE notification_service_bot SET next_poll=$2,issue=$3,last_ok=CASE WHEN $3='' THEN $4 ELSE last_ok END WHERE revision=$1`, rev, now+delay, code, now)
		return err
	}
	ch, err := s.telegramBot(ctx, bot)
	if err != nil || !strings.HasPrefix(ch.Token, strconv.FormatInt(identity, 10)+":") {
		return finish("BOT_CHANGED", 60)
	}
	var updates []telegramUpdate
	r := s.telegramAPI(ctx, ch, "getUpdates", map[string]any{"offset": cursor, "limit": 10, "timeout": 0, "allowed_updates": []string{"message"}}, &updates)
	if r.state != "accepted" {
		return finish(r.code, max(30, r.wait))
	}
	for _, u := range updates {
		if u.ID < cursor {
			continue
		}
		var reply string
		err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
			tag, err := tx.Exec(ctx, `UPDATE notification_service_bot SET cursor_id=$2 WHERE revision=$1 AND cursor_id<=$3`, rev, u.ID+1, u.ID)
			if err != nil || tag.RowsAffected() == 0 {
				return err
			}
			reply, err = s.botMessage(ctx, tx, bot, identity, u, now)
			return err
		})
		if err != nil {
			return err
		}
		if reply != "" {
			s.telegramAPI(ctx, ch, "sendMessage", map[string]any{"chat_id": u.Message.Chat.ID, "text": reply, "disable_web_page_preview": true}, nil)
		}
	}
	return finish("", 4)
}
func (s *Server) runTelegram(ctx context.Context) {
	tick := time.NewTicker(4 * time.Second)
	defer tick.Stop()
	for ctx.Err() == nil {
		_ = s.pollTelegram(ctx, time.Now().Unix())
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
