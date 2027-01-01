package control

import (
	"context"
	"slices"

	"github.com/jackc/pgx/v5"
)

// Assistance uses the conversation transport but never a broadcast or an
// inbox record. Do not address anyone other than this exact device login.
func allowsAssistReminder(ctx context.Context, db channelReader) (bool, error) {
	r, rev, err := readNoticeRule(ctx, db, "support.reply")
	return rev == 0 || r.Enabled && slices.Contains(r.Channels, "push"), err
}
func queueAssistReminder(q *request, tx pgx.Tx, grant string, now int64) error {
	if allow, err := allowsAssistReminder(q, tx); err != nil || !allow {
		return err
	}
	_, err := tx.Exec(q, `INSERT INTO push_jobs(seq,binding,due,created,assist_grant)
 SELECT m.seq,d.binding,$2::bigint+15,$2,g.id
 FROM assist_grants g JOIN assist_endpoints e ON e.target=g.target
 JOIN support_threads t ON t.id=g.thread_id
 JOIN support_messages m ON m.thread_id=g.thread_id AND m.actor='desk/system' AND m.op_key='assist-'||g.id||'-'||g.round_no::text
 JOIN push_devices d ON d.session_digest=e.login AND d.owner=t.account_id
 WHERE g.id=$1 AND d.enabled AND d.platform<>'' AND d.channel<>'staff_apns' AND d.last_seen>$2-2592000
 AND NOT(d.active_thread=t.id AND d.visible_until>$2)
 AND NOT EXISTS(SELECT FROM notification_presence p WHERE p.session_digest=e.login AND p.thread_id=t.id AND p.until_at>$2)
 ORDER BY d.last_seen DESC,d.binding LIMIT 1 ON CONFLICT DO NOTHING`, grant, now)
	return err
}

// Opening the target conversation silences a reminder even if read receipts
// from other devices have not arrived. It never accepts an authorization.
func silenceAssistReminder(q *request, tx pgx.Tx, thread string) error {
	_, err := tx.Exec(q, `UPDATE push_jobs j SET state='skipped',code='VISIBLE'
 FROM assist_grants g JOIN assist_endpoints e ON e.target=g.target
 WHERE j.assist_grant<>'' AND j.assist_grant=g.id AND j.state='queued' AND g.thread_id=$1 AND e.login=$2`, thread, q.token)
	return err
}
