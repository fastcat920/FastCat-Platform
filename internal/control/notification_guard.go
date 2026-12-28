package control

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"fastcat.local/platform/internal/clouddesk"
	"github.com/jackc/pgx/v5"
)

// Never store raw delivery addresses in the general-purpose queue. Snapshot
// the intended destination, then compare again on dispatch and manual retry.
func (s *Server) noticeTarget(channel, value string) string {
	h := hmac.New(sha256.New, s.Key.Seed())
	h.Write([]byte("fastcat/notice/target/v1/" + channel + "/" + value))
	return hex.EncodeToString(h.Sum(nil))
}
func (s *Server) noticeGroupKey(g clouddesk.TelegramChannel) string {
	return s.noticeTarget("group", strings.ToLower(strings.TrimSpace(g.Chat))+"/"+strconv.FormatInt(g.Topic, 10))
}

// Several configured bots can serve the same chat/topic. One event should
// reach that destination once, including an existing certificate reminder.
func (s *Server) groupRoutes(ctx context.Context, tx pgx.Tx, e noticeEvent, ids []int64) (map[string]string, error) {
	routes := map[string]string{}
	if len(ids) == 0 {
		return routes, nil
	}
	channels, err := clouddesk.TelegramChannels(ctx, tx, s.Key.Seed(), 0)
	if err != nil {
		return nil, err
	}
	byID := map[int64]string{}
	for _, ch := range channels {
		if ch.Enabled && ch.Chat != "" {
			byID[ch.ID] = s.noticeGroupKey(ch)
		}
	}
	seen := map[string]bool{}
	if e.Kind == "ops.certificate" {
		if id, err := strconv.ParseInt(e.Fields["legacy_channel"], 10, 64); err == nil {
			seen[byID[id]] = true
		}
	}
	for _, id := range ids {
		key := byID[id]
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		routes["group:"+strconv.FormatInt(id, 10)] = key
	}
	return routes, nil
}

// Quarantine malformed producer data instead of blocking all later events
// on a failed JSON/SQL conversion. The full fields stay server-side.
func (e *noticeEvent) decode(raw []byte) bool {
	if json.Unmarshal(raw, &e.Fields) != nil || strings.HasPrefix(e.Target, "group:") {
		return false
	}
	if e.Fields["preview"] == "yes" {
		return true
	}
	for _, key := range []string{"incident", "seq", "reward_id"} {
		if value, ok := e.Fields[key]; ok {
			if n, err := strconv.ParseInt(value, 10, 64); err != nil || n <= 0 {
				return false
			}
		}
	}
	if strings.HasPrefix(e.Kind, "desk.") || e.Kind == "support.reply" {
		return e.Fields["seq"] != "" && e.Fields["resource"] != ""
	}
	return true
}

// Last short database operation before a network request. An expired worker
// cannot transmit on a lease already reclaimed by another process.
func (s *Server) markTransmitting(ctx context.Context, j noticeJob) bool {
	stmt := `UPDATE notification_deliveries d SET code='IN_FLIGHT'
 WHERE d.id=$1 AND d.lease=$2 AND d.state='sending' AND d.code='PREFLIGHT'`
	args := []any{j.id, j.lease}
	if isAnn(j.kind, j.fields) {
		// Recheck using the publication clock immediately before sending.
		args = append(args, time.Now().Unix())
		stmt += ` AND EXISTS(SELECT FROM notification_messages m JOIN announcement_list a ON a.id=m.resource AND a.round=m.ann_round
 WHERE m.id=d.message_id AND m.read_at=0 AND a.published AND a.starts<=$3 AND (a.ends=0 OR a.ends>$3)
 AND ann_recipient(a.policy,m.recipient,$3))`
	}
	result, err := s.DB.Exec(ctx, stmt, args...)
	return err == nil && result.RowsAffected() == 1
}

func (s *Server) mailTarget(ctx context.Context, db channelReader, uid string) (string, string, error) {
	var email string
	err := db.QueryRow(ctx, "SELECT email FROM accounts WHERE id=$1 AND NOT suspended AND closed_at=0", uid).Scan(&email)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", nil
	}
	if err != nil {
		return "", "", err
	}
	return email, s.noticeTarget("mail", email), nil
}
