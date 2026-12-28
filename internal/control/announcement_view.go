package control

import (
	"github.com/jackc/pgx/v5"
	"slices"
	"time"
)

// A banner impression is not a read. An eligible foreground window can
// claim the one urgent prompt, using the same round lock as the outbox.
func (s *Server) announcementView(q *request) (any, error) {
	var input struct {
		ID              string
		Round, Revision int64
	}
	if q.decode(&input) != nil || !shortName.MatchString(input.ID) || input.Round < 0 || input.Revision <= 0 {
		return nil, bad
	}
	var response struct {
		Prompt bool  `json:"prompt"`
		Retry  int64 `json:"retry"`
	}
	now := time.Now().Unix()
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if err := lockAnn(q, tx, input.ID, q.account); err != nil {
			return err
		}
		var policy announcementOptions
		err := tx.QueryRow(q, `SELECT policy FROM announcement_list WHERE `+announcementOpen+` AND id=$2 AND round=$3 AND revision=$4 AND ann_can_read(policy,$5,$6,$1)`, now, input.ID, input.Round, input.Revision, q.account, q.device).Scan(&policy)
		if err == pgx.ErrNoRows {
			return nil
		}
		if err != nil {
			return err
		}
		var read, prompted int64
		var dismissed bool
		err = tx.QueryRow(q, `INSERT INTO announcement_receipts(article,round,account_id,received,shown) VALUES($1,$2,$3,$4,$4)
 ON CONFLICT(article,round,account_id) DO UPDATE SET shown=CASE WHEN announcement_receipts.shown=0 THEN excluded.shown ELSE announcement_receipts.shown END RETURNING read_at,prompted,dismissed`, input.ID, input.Round, q.account, now).Scan(&read, &prompted, &dismissed)
		if err != nil || dismissed || read != 0 || prompted != 0 || policy.Level != "urgent" || policy.Silent || policy.Device == "inbox" {
			return err
		}
		const kind = "announcement.urgent"
		rule, _, err := readNoticeRule(q, tx, kind)
		if err != nil || !rule.Enabled || len(rule.Members) > 0 && !slices.Contains(rule.Members, q.account) {
			return err
		}
		prefs, _, err := noticePrefs(q, tx, q.account)
		if err != nil || slices.Contains(prefs.Muted, kind) {
			return err
		}
		if due := noticeDue(now, rule, prefs); due > now {
			response.Retry = due
			return nil
		}
		_, err = tx.Exec(q, "UPDATE announcement_receipts SET prompted=$4 WHERE article=$1 AND round=$2 AND account_id=$3", input.ID, input.Round, q.account, now)
		response.Prompt = err == nil
		return err
	})
	return response, err
}
