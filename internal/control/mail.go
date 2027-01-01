package control

import (
	"context"
	_ "embed"
	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
	"net/http"
	"strings"
	"time"
)

//go:embed mail.sql
var mailSchema string

type mailConfig struct {
	Host       string `json:"host"`
	Port       int    `json:"port"`
	Encryption string `json:"encryption"`
	Username   string `json:"username"`
	From       string `json:"from"`
	Name       string `json:"name"`
	Template   string `json:"template"`
	Coupon     bool   `json:"coupon"`
	Expire     bool   `json:"expire"`
	Traffic    bool   `json:"traffic"`
}
type mailState struct {
	Revision    int64      `json:"revision"`
	Enabled     bool       `json:"enabled"`
	Settings    mailConfig `json:"settings"`
	HasPassword bool       `json:"has_password"`
	Recipient   string     `json:"recipient"`
	Fallback    bool       `json:"fallback"`
	TestedAt    int64      `json:"tested_at"`
	TestOK      bool       `json:"test_ok"`
}

func (s *Server) mailRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /v1/admin/mail", s.wrap(s.mailRead, "admin"))
	m.HandleFunc("POST /v1/admin/mail/save", s.wrap(s.mailSave, "admin"))
	m.HandleFunc("POST /v1/admin/mail/test", s.wrap(s.mailTest, "admin"))
}
func (s *Server) mailState(ctx context.Context, db channelReader) (mailState, []byte, error) {
	var v mailState
	var sealed []byte
	e := db.QueryRow(ctx, "SELECT revision,enabled,settings,secret,tested_at,test_ok FROM mail_channel WHERE singleton").Scan(&v.Revision, &v.Enabled, &v.Settings, &sealed, &v.TestedAt, &v.TestOK)
	v.HasPassword = len(sealed) > 0
	v.Fallback = s.Mailer != nil
	if v.Revision == 0 {
		v.Settings = mailConfig{Template: "default", Port: 465, Encryption: "ssl", Name: "FastCat"}
	}
	return v, sealed, e
}
func (s *Server) mailRead(q *request) (any, error) {
	v, _, e := s.mailState(q, s.DB)
	v.Recipient = q.staff.Email
	return v, e
}
func (s *Server) mailEnabled(ctx context.Context, db channelReader) bool {
	if s.Mailer != nil {
		return true
	}
	var on bool
	return db.QueryRow(ctx, "SELECT enabled FROM mail_channel WHERE singleton").Scan(&on) == nil && on
}
func (s *Server) mailSave(q *request) (any, error) {
	var v struct {
		Revision int64
		Enabled  bool
		Settings mailConfig
		Password string
	}
	if q.decode(&v) != nil || len(v.Password) > 1024 || strings.ContainsAny(v.Password, "\x00\r\n") {
		return nil, bad
	}
	c := v.Settings
	c.Host = strings.ToLower(strings.TrimSpace(c.Host))
	c.Username = strings.TrimSpace(c.Username)
	c.From = email(c.From)
	c.Name = strings.TrimSpace(c.Name)
	if !c.valid() {
		return nil, api.Error{Code: "smtp_config"}
	}
	e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if e := lockPlan(q, tx); e != nil {
			return e
		}
		old, sealed, e := s.mailState(q, tx)
		if e != nil {
			return e
		}
		if old.Revision != v.Revision {
			return conflict
		}
		if !v.Enabled && s.Mailer == nil {
			var required bool
			if e := tx.QueryRow(q, "SELECT EXISTS(SELECT FROM registration_settings WHERE enabled AND verify)").Scan(&required); e != nil {
				return e
			}
			if required {
				return api.Error{Code: "smtp_required"}
			}
		}
		if v.Password != "" {
			sealed = s.credentialCipher("FastCat SMTP v1").Seal(nil, nil, []byte(v.Password), nil)
		} else if !old.HasPassword || old.Settings.Host != c.Host || old.Settings.Port != c.Port || old.Settings.Encryption != c.Encryption || old.Settings.Username != c.Username {
			return api.Error{Code: "smtp_password"}
		}
		_, e = tx.Exec(q, "UPDATE mail_channel SET settings=$1,enabled=$2,secret=$3,revision=revision+1,tested_at=0,test_ok=false WHERE singleton", c, v.Enabled, sealed)
		if e != nil {
			return e
		}
		_, e = tx.Exec(q, `DELETE FROM member_messages WHERE kind!='manual' AND (NOT $1 OR NOT coalesce(($2::jsonb->>kind)::boolean,false))`, v.Enabled, c)
		return e
	})
	return api.Result{OK: e == nil}, e
}
func (s *Server) mailTest(q *request) (any, error) {
	var in struct {
		Revision  int64
		Recipient string
	}
	if q.decode(&in) != nil || !s.throttle(q.r, "smtp-test", 5) {
		return nil, bad
	}
	to := email(q.staff.Email)
	if to == "" {
		to = email(in.Recipient)
	}
	if to == "" {
		return nil, bad
	}
	v, sealed, e := s.mailState(q, s.DB)
	if e != nil {
		return nil, e
	}
	if v.Revision != in.Revision || !v.HasPassword {
		return nil, conflict
	}
	e = s.smtpSend(q, v.Settings, sealed, id(), map[string]string{"recipient": to, "subject": "测试邮件", "text": "您的 SMTP 邮件通知配置已通过发送测试。"})
	ok := e == nil
	_, err := s.DB.Exec(q, "UPDATE mail_channel SET tested_at=$1,test_ok=$2 WHERE revision=$3", time.Now().Unix(), ok, v.Revision)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, api.Error{Code: "smtp_failed"}
	}
	return api.Result{OK: true}, nil
}
func (s *Server) sendMail(ctx context.Context, key string, msg any) error {
	v, sealed, e := s.mailState(ctx, s.DB)
	if e != nil {
		return e
	}
	if v.Enabled {
		return s.smtpSend(ctx, v.Settings, sealed, key, msg)
	}
	if s.Mailer != nil {
		return s.Mailer.Send(ctx, key, msg)
	}
	return api.Error{Code: "mail_disabled"}
}

func (s *Server) queueReminders(ctx context.Context) error {
	_, err := s.DB.Exec(ctx, `WITH due AS (
 SELECT a.id,k.kind,k.cycle FROM accounts a JOIN account_plans p ON p.account_id=a.id CROSS JOIN mail_channel m
 CROSS JOIN LATERAL (VALUES ('expire',a.expires,a.expires<=$1::bigint+86400),('traffic',a.period,a.used::numeric*100>=(p.quota+a.bonus_bytes)::numeric*95 AND a.used<(p.quota+a.bonus_bytes))) k(kind,cycle,needed)
 WHERE m.enabled AND m.settings->>k.kind='true' AND a.closed_at=0 AND NOT a.suspended AND a.expires>$1 AND k.needed
 AND NOT EXISTS(SELECT FROM notification_rules n WHERE n.kind=CASE k.kind WHEN 'expire' THEN 'plan.expiring' ELSE 'traffic.low' END)
 AND NOT EXISTS(SELECT FROM notification_preferences pref WHERE pref.account_id=a.id AND ((pref.config->'disabled')?'mail' OR (pref.config->'muted')?(CASE k.kind WHEN 'expire' THEN 'plan.expiring' ELSE 'traffic.low' END)))
 AND NOT EXISTS(SELECT FROM mail_reminded r WHERE r.account_id=a.id AND r.kind=k.kind AND r.cycle=k.cycle)
 ORDER BY a.id,k.kind LIMIT 500
 ), claimed AS (
 INSERT INTO mail_reminded(account_id,kind,cycle) SELECT * FROM due ON CONFLICT(account_id,kind) DO UPDATE SET cycle=excluded.cycle WHERE mail_reminded.cycle<>excluded.cycle RETURNING *
 )
 INSERT INTO member_messages(id,account_id,kind,subject,body)
 SELECT kind||'-'||account_id||'-'||cycle,account_id,kind,
 CASE WHEN kind='expire' THEN '套餐即将到期' ELSE '流量即将用尽' END,
 CASE WHEN kind='expire' THEN '您的套餐将在 24 小时内到期，请在会员中心查看并及时续费。' ELSE '本周期流量已使用至少 95%，请在会员中心查看剩余流量。' END
 FROM claimed ON CONFLICT DO NOTHING`, time.Now().Unix())
	return err
}
