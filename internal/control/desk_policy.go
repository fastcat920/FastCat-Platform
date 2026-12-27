package control

import (
	"context"
	_ "embed"
	"net/http"
	"strconv"
	"strings"
	"time"

	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
)

//go:embed desk_policy.sql
var deskPolicySchema string

func (s *Server) deskPolicyRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /v1/admin/support/policy", s.wrap(s.supportPolicy, "admin"))
	m.HandleFunc("POST /v1/admin/support/policy", s.wrap(s.supportPolicy, "admin"))
}

type deskPolicy struct {
	Revision             int64             `json:"revision"`
	Mode                 string            `json:"mode"`
	Channels             map[string]string `json:"channels"`
	Start                int               `json:"start"`
	End                  int               `json:"end"`
	AutoAssign           bool              `json:"autoAssign"`
	OfflineSeconds       int64             `json:"offlineSeconds"`
	FirstResponseSeconds int64             `json:"firstResponseSeconds"`
	EscalationSeconds    int64             `json:"escalationSeconds"`
	Welcome              string            `json:"welcome"`
	Queue                string            `json:"queue"`
	AgentID              string            `json:"agentId"`
	AITimeoutSeconds     int               `json:"aiTimeoutSeconds"`
	MaxRounds            int               `json:"maxRounds"`
}

func readDeskPolicy(ctx context.Context, db rowsReader) (deskPolicy, error) {
	var p deskPolicy
	err := db.QueryRow(ctx, "SELECT config,revision FROM desk_policy WHERE singleton").Scan(&p, &p.Revision)
	return p, err
}

// As with notification_on_duty, the daily interval uses UTC+8. Start is
// inclusive, end exclusive, and an overnight interval can cross midnight.
func (p deskPolicy) modeFor(channel string, now int64) string {
	mode := p.Mode
	if override, ok := p.Channels[channel]; ok {
		mode = override
	}
	switch mode {
	case "human_first", "ai_first":
		return mode
	case "schedule":
		local := time.Unix(now, 0).UTC().Add(8 * time.Hour)
		minute := local.Hour()*60 + local.Minute()
		if p.Start < p.End && minute >= p.Start && minute < p.End || p.Start > p.End && (minute >= p.Start || minute < p.End) {
			return "human_first"
		}
		return "ai_first"
	default:
		return "manual"
	}
}

func validDeskMode(mode string) bool {
	return mode == "manual" || mode == "human_first" || mode == "ai_first" || mode == "schedule"
}

func (p deskPolicy) valid() bool {
	for channel, mode := range p.Channels {
		if (channel != "guest" && channel != "member" && channel != "client") || !validDeskMode(mode) {
			return false
		}
	}
	return p.Revision >= 0 && validDeskMode(p.Mode) && p.Start >= 0 && p.Start < 1440 && p.End >= 0 && p.End < 1440 && p.Start != p.End &&
		p.OfflineSeconds >= 5 && p.OfflineSeconds <= 3600 && p.FirstResponseSeconds >= 10 && p.OfflineSeconds <= p.FirstResponseSeconds &&
		p.FirstResponseSeconds < p.EscalationSeconds && p.EscalationSeconds >= 30 && p.EscalationSeconds <= 86400 &&
		p.AITimeoutSeconds >= 5 && p.AITimeoutSeconds <= 60 && p.MaxRounds >= 1 && p.MaxRounds <= 100 &&
		(p.AgentID == "" || shortName.MatchString(p.AgentID)) && aiText(p.Welcome, 0, 500) && aiText(p.Queue, 0, 500)
}

func (p deskPolicy) usesAI() bool {
	if p.Mode != "manual" {
		return true
	}
	for _, mode := range p.Channels {
		if mode != "manual" {
			return true
		}
	}
	return false
}

func (s *Server) supportPolicy(q *request) (any, error) {
	if q.staff.Role != "manager" {
		return nil, forbidden
	}
	if q.r.Method == http.MethodGet {
		return readDeskPolicy(q, s.DB)
	}
	var p deskPolicy
	if q.decode(&p) != nil || !p.valid() {
		return nil, bad
	}
	p.Welcome, p.Queue = strings.TrimSpace(p.Welcome), strings.TrimSpace(p.Queue)
	if p.Channels == nil {
		p.Channels = map[string]string{}
	}
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		var old deskPolicy
		err := tx.QueryRow(q, "SELECT config,revision FROM desk_policy WHERE singleton AND revision=$1 FOR UPDATE", p.Revision).Scan(&old, &old.Revision)
		if err == pgx.ErrNoRows {
			return conflict
		}
		if err != nil {
			return err
		}
		if p.usesAI() {
			// Match /ai/options. A disabled primary can still have a working fallback.
			var usable bool
			err = tx.QueryRow(q, `SELECT EXISTS(SELECT FROM support_ai_agents a
 JOIN support_ai_models m ON m.id IN(a.model,a.fallback)
 JOIN support_ai_providers pr ON pr.id=m.provider
 WHERE a.id=$1 AND a.enabled AND m.kind='chat' AND m.enabled AND pr.enabled FOR SHARE OF a,m,pr)`, p.AgentID).Scan(&usable)
			if err != nil {
				return err
			}
			if !usable {
				return api.Error{Code: "ai_disabled"}
			}
		}
		err = tx.QueryRow(q, `UPDATE desk_policy SET config=$1::jsonb-'revision',revision=revision+1
 WHERE singleton RETURNING revision`, p).Scan(&p.Revision)
		if err != nil {
			return err
		}
		return auditChanges(q, tx, "desk-policy", "接待设置", p.changesFrom(old)...)
	})
	return p, err
}

// Never put message bodies or model credentials in the audit trail.
func (p deskPolicy) changesFrom(old deskPolicy) []auditChange {
	number := func(v int64) string { return strconv.FormatInt(v, 10) }
	changes := []auditChange{
		{"修订", number(old.Revision), number(p.Revision)},
		{"接待模式", old.Mode, p.Mode},
		{"官网访客", old.Channels["guest"], p.Channels["guest"]},
		{"会员中心", old.Channels["member"], p.Channels["member"]},
		{"客户端", old.Channels["client"], p.Channels["client"]},
		{"开始分钟", strconv.Itoa(old.Start), strconv.Itoa(p.Start)},
		{"结束分钟", strconv.Itoa(old.End), strconv.Itoa(p.End)},
		switchChange("自动分配", old.AutoAssign, p.AutoAssign),
		{"离线等待秒数", number(old.OfflineSeconds), number(p.OfflineSeconds)},
		{"首响秒数", number(old.FirstResponseSeconds), number(p.FirstResponseSeconds)},
		{"升级秒数", number(old.EscalationSeconds), number(p.EscalationSeconds)},
		{"智能体", old.AgentID, p.AgentID},
		{"AI 超时秒数", strconv.Itoa(old.AITimeoutSeconds), strconv.Itoa(p.AITimeoutSeconds)},
		{"自动回复轮次", strconv.Itoa(old.MaxRounds), strconv.Itoa(p.MaxRounds)},
	}
	if old.Welcome != p.Welcome {
		changes = append(changes, auditChange{"欢迎语", "", "已调整"})
	}
	if old.Queue != p.Queue {
		changes = append(changes, auditChange{"排队语", "", "已调整"})
	}
	return changes
}
