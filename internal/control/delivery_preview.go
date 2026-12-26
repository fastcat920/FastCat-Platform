package control

import (
	"encoding/json"
	"errors"
	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
	"strings"
	"time"
)

// Uses the account-bound network read path without a sign-in, session, grant,
// probe, traffic record or device heartbeat. Only the management projection is returned.
func (s *Server) previewDelivery(q *request) (any, error) {
	var input struct {
		Member        int64
		Email, Device string
	}
	if q.decode(&input) != nil || (input.Member > 0) == (input.Email != "") || input.Member < 0 || len(input.Device) > 128 {
		return nil, bad
	}
	if input.Email != "" {
		input.Email = email(strings.TrimSpace(input.Email))
		if input.Email == "" {
			return nil, bad
		}
	}
	out := map[string]any{}
	err := pgx.BeginTxFunc(q, s.DB, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		var uid, mail, override, plan string
		var member int64
		var suspended bool
		var devices json.RawMessage
		err := tx.QueryRow(q, `SELECT a.id,a.member_no,a.email,p.name,coalesce(g.name,''),a.suspended,
   coalesce((SELECT jsonb_agg(jsonb_build_object('name',d.name,'platform',d.platform,'id',d.id) ORDER BY d.last_seen DESC,d.id) FROM devices d WHERE d.account_id=a.id AND NOT d.revoked),'[]'::jsonb)
   FROM accounts a JOIN plans p ON p.id=a.plan_id LEFT JOIN account_access u ON u.account_id=a.id LEFT JOIN access_groups g ON g.id=u.group_id
   WHERE a.closed_at=0 AND (($1::bigint>0 AND a.member_no=$1) OR ($2::text<>'' AND a.email=$2))`, input.Member, input.Email).Scan(&uid, &member, &mail, &plan, &override, &suspended, &devices)
		if errors.Is(err, pgx.ErrNoRows) {
			return api.Error{Code: "unknown_account"}
		}
		if err != nil {
			return err
		}
		if input.Device != "" {
			var exists bool
			if err = tx.QueryRow(q, "SELECT EXISTS(SELECT 1 FROM devices WHERE account_id=$1 AND id=$2 AND NOT revoked)", uid, input.Device).Scan(&exists); err != nil {
				return err
			}
			if !exists {
				return bad
			}
		}
		now := time.Now().Unix()
		nw, err := s.networkSnapshot(q, tx, uid, input.Device, now)
		if err != nil {
			return err
		}
		if suspended {
			nw.Unavailable = "suspended"
		}
		nodes := make([]map[string]any, 0, len(nw.Lines))
		seen := []string{}
		for _, l := range nw.Lines {
			fallbacks, race := 0, false
			if l.Entrances != nil {
				fallbacks = len(l.Entrances.Fallback)
				race = l.Entrances.Race
			}
			nodes = append(nodes, map[string]any{"id": l.ID, "name": l.Name, "rate": l.RateBP, "fallbacks": fallbacks, "race": race})
			seen = append(seen, l.ID)
		}
		skipped, err := projection(q, tx, `SELECT l.id,l.name,CASE WHEN l.retired_at IS NOT NULL THEN '已停用' WHEN NOT l.enabled THEN '未启用'
   WHEN $3::text NOT IN ('','no_authorized_line','temporarily_unavailable') THEN '账号受限'
   WHEN NOT ag.enabled THEN '服务器未启用' ELSE '暂无健康链路' END reason
   FROM authorized_account_lines pl JOIN lines l ON l.id=pl.line_id JOIN agents ag ON ag.id=l.agent_id
   WHERE pl.account_id=$1 AND l.id<>ALL($2::text[]) ORDER BY l.display_rank,l.name,l.id`, uid, seen, nw.Unavailable)
		if err != nil {
			return err
		}
		out = map[string]any{"at": now, "member": member, "email": mail, "override": override, "plan": plan, "devices": devices, "nodes": nodes, "groups": nw.Groups, "unavailable": nw.Unavailable, "version": nw.Version, "skipped": skipped}
		return nil
	})
	return out, err
}
