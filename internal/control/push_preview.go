package control

import (
	"context"
	"errors"
	"strings"

	"fastcat.local/platform/internal/mobilepush"
	"github.com/jackc/pgx/v5"
)

// Only resolve a single, still-visible message at delivery time. Neither queue
// retains a copy of the text. Re-read the device preference for delayed sends.
func (s *Server) chatPushAlert(ctx context.Context, binding, thread string, seq, now int64, language string) (*mobilepush.ChatAlert, error) {
	var sender, text string
	var fromStaff, member, image bool
	err := s.DB.QueryRow(ctx, `SELECT m.from_staff,t.account_id IS NOT NULL,m.file_id IS NOT NULL,
 CASE WHEN m.from_staff THEN m.sender
 WHEN t.assigned=seat.id AND (seat.role='manager' OR 'profile'=ANY(coalesce(duty.capabilities,'{profile}'::text[])))
 THEN coalesce(split_part(a.email,'@',1),'') ELSE '' END, m.body
 FROM push_devices d
 JOIN support_threads t ON t.id=$3
 JOIN support_messages m ON m.thread_id=t.id AND m.seq=$4 AND m.round_no=t.round_no
 LEFT JOIN accounts a ON a.id=t.account_id
 LEFT JOIN staff seat ON d.channel='staff_apns' AND seat.id=d.owner
 LEFT JOIN accounts staff_account ON staff_account.id=seat.account_id
 LEFT JOIN notification_duty duty ON duty.staff_id=seat.id
 WHERE d.binding=$2 AND d.enabled AND d.chat_preview AND `+reachableDeskThread+`
 AND m.actor<>'desk/system' AND (
 (d.channel='user_apns' AND d.platform='ios' AND t.account_id=d.owner AND m.from_staff AND m.seq>t.member_seen)
 OR (d.channel='staff_apns' AND NOT m.from_staff AND m.seq>t.staff_seen AND seat.enabled
 AND (seat.account_id IS NULL OR (NOT staff_account.suspended AND staff_account.closed_at=0))
 AND coalesce(duty.seat_enabled,true) AND (t.assigned IS NULL OR t.assigned=seat.id)
 AND (seat.role IN ('manager','support') OR 'support'=ANY(seat.extra_roles))))`,
		now, binding, thread, seq).Scan(&fromStaff, &member, &image, &sender, &text)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return chatAlert(language, fromStaff, member, image, sender, text), nil
}

// Screen the complete message before shortening it. Truncating first could
// conceal a credential marker while leaving the value visible.
func chatAlert(lang string, fromStaff, member, image bool, sender, body string) *mobilepush.ChatAlert {
	label, picture := "访客", "[图片]"
	if fromStaff {
		label = "快猫客服"
	} else if member {
		label = "会员"
	}
	if lang == "en" {
		label, picture = "Visitor", "[Image]"
		if fromStaff {
			label = "FastCat Support"
		} else if member {
			label = "Member"
		}
	}
	if sender != "" && deskRisk(sender) == "" {
		label = previewLine(sender, 32)
	}
	if image {
		body = picture
	} else {
		switch deskRisk(body) {
		case "":
		case "requested":
			// Consistent with the queue preview, even if a handoff request also contains a secret.
			if fromStaff {
				return nil
			}
			body = "请求人工接待"
			if lang == "en" {
				body = "Requested a human agent"
			}
		default:
			return nil
		}
	}
	return &mobilepush.ChatAlert{Title: label, Body: previewLine(body, 80)}
}

func previewLine(s string, limit int) string {
	chars := []rune(strings.Join(strings.Fields(s), " "))
	if len(chars) <= limit {
		return string(chars)
	}
	return strings.TrimSpace(string(chars[:limit-1])) + "…"
}
