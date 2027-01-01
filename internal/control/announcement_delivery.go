package control

import (
	"context"
	"slices"

	"github.com/jackc/pgx/v5"
)

// Explicit, saved administrator rules are an upper bound on a publication.
// A publication can narrow them. A user may narrow them again.
func (p announcementOptions) validateDelivery() bool {
	if !slices.Contains([]string{"", "smart", "mobile", "all", "inbox"}, p.Device) || !uniqueValues(p.Channels) {
		return false
	}
	for _, ch := range p.Channels {
		if !slices.Contains([]string{"push", "telegram", "mail"}, ch) || ch == "push" && !p.App || p.Device == "inbox" || !p.Member && !p.App {
			return false
		}
	}
	return p.Wait == 0 || p.Wait >= 60 && p.Wait <= 43200
}

func (p announcementOptions) delivery(r noticeRule) noticeRule {
	if len(p.Channels) > 0 {
		channels := []string{"inbox"}
		for _, ch := range []string{"push", "telegram", "mail"} {
			if slices.Contains(p.Channels, ch) && (!r.saved || slices.Contains(r.Channels, ch)) {
				channels = append(channels, ch)
			}
		}
		r.Channels = channels
		if !r.saved && p.Level != "urgent" && len(channels) > 2 {
			r.Mode = "unread"
		}
	}
	if !p.App {
		r.Channels = slices.DeleteFunc(slices.Clone(r.Channels), func(ch string) bool { return ch == "push" })
	}
	if p.Device == "inbox" {
		r.Channels = []string{"inbox"}
	}
	if p.Wait != 0 && !r.saved {
		r.Delay = p.Wait
	}
	return r
}

func (p announcementOptions) allDevices() bool {
	return p.Device == "all" || p.Device == "" && p.Level == "urgent"
}

func (p announcementOptions) endpoints(ctx context.Context, tx pgx.Tx, uid string, now int64) ([]string, error) {
	n := 1
	if p.allDevices() {
		n = 0
	}
	rows, err := tx.Query(ctx, `SELECT endpoint FROM ann_endpoints($1,$2,$3) ORDER BY seen DESC,(platform IN ('ios','android')) DESC,dev LIMIT nullif($4,0)`, p, uid, now, n)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

func (a announcement) matchesEvent(kind string) bool { return kind == "announcement."+a.Policy.Level }
func (p noticePreferences) marketingAllowed() bool   { return p.Marketing != nil && *p.Marketing }

// Cap external campaigns per account across devices. The inbox is unaffected.
func (a announcement) campaign(ctx context.Context, tx pgx.Tx, uid string, now int64, p noticePreferences, r *noticeRule) error {
	if a.Policy.Level != "marketing" {
		return nil
	}
	if !p.marketingAllowed() {
		r.Channels = []string{"inbox"}
		return nil
	}
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", "announcement/marketing/"+uid); err != nil {
		return err
	}
	var recent bool
	err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM notification_messages m JOIN notification_events e ON e.id=m.event_id JOIN notification_deliveries d ON d.message_id=m.id
 WHERE m.recipient=$1 AND m.ann_round IS NOT NULL AND e.kind='announcement.marketing' AND m.created>$2 AND d.channel<>'inbox'
 AND d.state IN ('queued','sending','accepted','unknown'))`, uid, now-86400).Scan(&recent)
	if recent {
		r.Channels = []string{"inbox"}
	}
	return err
}

func annDeliveryTime(ts int64, r noticeRule, p noticePreferences, level, channel string, pos int) int64 {
	// Start the fallback clock after the quiet period. An initial channel
	// that is unavailable does not cause multiple reminders upon waking.
	start := noticeDue(ts, r, p)
	if r.Mode == "unread" {
		return noticeDue(start+int64(pos-1)*r.Delay, r, p)
	}
	if level == "urgent" && channel == "mail" && r.Mode == "parallel" {
		return noticeDue(start+r.Delay, r, p)
	}
	return start
}

func (s *Server) annDeliveryCheck(ctx context.Context, j noticeJob, now int64, r noticeRule, p noticePreferences) (noticeRule, string, error) {
	a, ok, err := currentAnn(ctx, s.DB, j.fields, j.uid, now)
	if err != nil || !ok || !a.matchesEvent(j.kind) {
		return r, "WITHDRAWN", err
	}
	j.fields["headline"] = a.headline(j.language)
	r = a.Policy.delivery(r)
	if !slices.Contains(r.Channels, j.channel) {
		return r, "DISABLED", nil
	}
	if a.Policy.Level == "marketing" && !p.marketingAllowed() {
		return r, "MUTED", nil
	}
	var seen, read int64
	err = s.DB.QueryRow(ctx, `SELECT coalesce(max(shown),0),coalesce(max(read_at),0) FROM announcement_receipts WHERE article=$1 AND round=$2 AND account_id=$3`, a.ID, a.Round, j.uid).Scan(&seen, &read)
	if err != nil || read > 0 || j.read > 0 {
		return r, "READ", err
	}
	if j.channel == "push" {
		if !a.Policy.allDevices() && seen > 0 {
			return r, "SHOWN", nil
		}
		var active bool
		err = s.DB.QueryRow(ctx, "SELECT EXISTS(SELECT FROM ann_endpoints($1,$2,$3) WHERE endpoint=$4)", a.Policy, j.uid, now, j.endpoint).Scan(&active)
		if err != nil || !active {
			return r, "DEVICE_CHANGED", err
		}
	}
	if j.channel == "mail" && a.Policy.Level == "urgent" && r.Mode == "parallel" {
		var unknown bool
		err = s.DB.QueryRow(ctx, `SELECT EXISTS(SELECT FROM notification_deliveries WHERE message_id=$1 AND channel<>'mail' AND state='unknown')`, j.mid).Scan(&unknown)
		if err != nil || unknown {
			return r, "FALLBACK_NOT_NEEDED", err
		}
	}
	return r, "", nil
}
