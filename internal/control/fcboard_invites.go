package control

import (
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

type FCBoardCommunity struct {
	Terms       []FCBoardTerms   `json:"terms"`
	Codes       []FCBoardInvite  `json:"codes"`
	Shares      []FCBoardShare   `json:"shares"`
	Rewards     []FCBoardReward  `json:"rewards"`
	Coupons     []FCBoardCoupon  `json:"coupons"`
	Cards       []FCBoardCard    `json:"cards"`
	Redemptions []FCBoardUse     `json:"redemptions"`
	Articles    []FCBoardArticle `json:"articles"`
	Tickets     []FCBoardTicket  `json:"tickets"`
}

// Export the effective, reviewed purchase discount and referral terms. An
// old plan level can override both the user's and site's configured rates.
type FCBoardTerms struct {
	User     int64 `json:"user_id"`
	Sponsor  int64 `json:"invite_user_id"`
	Discount int   `json:"member_bp"`
	Rate     int   `json:"referral_bp"`
	All      bool  `json:"all_orders"`
}
type FCBoardInvite struct {
	ID      int64  `json:"id"`
	User    int64  `json:"user_id"`
	Code    string `json:"code"`
	Status  int    `json:"status"`
	Visits  int64  `json:"pv"`
	Created int64  `json:"created_at"`
}
type FCBoardShare struct {
	ID      int64  `json:"id"`
	User    int64  `json:"invite_user_id"`
	Buyer   int64  `json:"user_id"`
	Number  string `json:"trade_no"`
	Basis   int64  `json:"order_amount"`
	Amount  int64  `json:"get_amount"`
	Created int64  `json:"created_at"`
}
type FCBoardReward struct {
	ID      int64  `json:"id"`
	Key     string `json:"event_key"`
	User    int64  `json:"user_id"`
	Buyer   int64  `json:"invited_user_id"`
	Order   int64  `json:"order_id"`
	Kind    string `json:"reward_type"`
	Value   int64  `json:"reward_value"`
	State   string `json:"status"`
	Created int64  `json:"created_at"`
	Granted int64  `json:"granted_at"`
}

func (job *fcImport) archiveBenefit(kind string, n, user int64, v any) error {
	if n <= 0 || job.accounts[user] == "" {
		job.report.issue(n, "invalid_"+kind+"_owner")
		return nil
	}
	tag, err := job.tx.Exec(job, "INSERT INTO fcboard_benefits VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING", job.data.Source, n, job.accounts[user], kind, v)
	if err == nil && tag.RowsAffected() != 1 {
		job.report.issue(n, "duplicate_"+kind)
	}
	return err
}

var oldInvite = regexp.MustCompile(`^[a-zA-Z0-9]{8}$`)

// Match the old panel's usable-code list. A disabled code is never eligible,
// even if its row has the newest timestamp.
func (x *FCBoardSnapshot) latestInvites() map[int64]FCBoardInvite {
	latest := make(map[int64]FCBoardInvite)
	for _, v := range x.Community.Codes {
		old := latest[v.User]
		if v.Status == 0 && (v.Created > old.Created || v.Created == old.Created && v.ID > old.ID) {
			latest[v.User] = v
		}
	}
	for _, u := range x.Users {
		if u.Deleted > 0 {
			delete(latest, u.ID)
		}
	}
	return latest
}

func (job *fcImport) importInvites() error {
	g := job.data.Community
	if g == nil {
		return nil
	}
	if g.Terms == nil || g.Codes == nil || g.Shares == nil || g.Rewards == nil || g.Coupons == nil || g.Cards == nil || g.Redemptions == nil || g.Articles == nil || g.Tickets == nil || job.data.Finance == nil {
		job.report.issue(0, "missing_community_tables")
		return nil
	}
	parents := map[int64]int64{}
	for _, v := range g.Terms {
		_, dup := parents[v.User]
		if dup || job.accounts[v.User] == "" || v.User == v.Sponsor || v.Sponsor != 0 && job.accounts[v.Sponsor] == "" || v.Rate < 0 || v.Rate > 10000 || v.Discount < 0 || v.Discount > 10000 {
			job.report.issue(v.User, "invalid_referral_terms")
			continue
		}
		parents[v.User] = v.Sponsor
	}
	// Check each chain once, including deep historical trees and disconnected cycles.
	done := map[int64]bool{0: true}
	for _, u := range job.data.Users {
		if _, ok := parents[u.ID]; !ok {
			job.report.issue(u.ID, "missing_referral_terms")
			continue
		}
		if done[u.ID] {
			continue
		}
		path := map[int64]bool{}
		for n := u.ID; !done[n]; n = parents[n] {
			if path[n] {
				job.report.issue(n, "invitation_cycle")
				break
			}
			path[n] = true
		}
		for n := range path {
			done[n] = true
		}
	}
	if len(job.report.Issues) > 0 {
		return nil
	}
	for _, v := range g.Terms {
		if _, e := job.tx.Exec(job, `UPDATE accounts SET inviter=nullif($2,''),member_bp=$3,referral_bp=$4,all_orders=$5,
        referral_override=true WHERE id=$1`, job.accounts[v.User], job.accounts[v.Sponsor], v.Discount, v.Rate, v.All); e != nil {
			return e
		}
		if v.Sponsor != 0 {
			job.report.Invitations++
		}
		if e := job.archiveBenefit("terms", v.User, v.User, v); e != nil {
			return e
		}
	}
	latest := job.data.latestInvites()
	known := map[string]bool{}
	ids := map[int64]bool{}
	for _, v := range g.Codes {
		if v.ID < 1 || ids[v.ID] || job.accounts[v.User] == "" || known[v.Code] || !oldInvite.MatchString(v.Code) || v.Status < 0 || v.Status > 1 || v.Visits < 0 || v.Created <= 0 || v.Created > job.data.Captured {
			job.report.issue(v.ID, "invalid_invitation")
			continue
		}
		known[v.Code] = true
		ids[v.ID] = true
		if latest[v.User].ID != v.ID {
			continue
		}
		var conflict bool
		if e := job.tx.QueryRow(job, "SELECT EXISTS(SELECT FROM accounts WHERE invite_code=$1 UNION ALL SELECT FROM fcboard_invites WHERE code=$1)", v.Code).Scan(&conflict); e != nil {
			return e
		}
		if conflict {
			job.report.issue(v.ID, "invite_conflict")
			continue
		}
	}
	if len(job.report.Issues) > 0 {
		return nil
	}
	for n, v := range latest {
		if _, e := job.tx.Exec(job, "UPDATE accounts SET invite_code=$1 WHERE id=$2", v.Code, job.accounts[n]); e != nil {
			return e
		}
	}
	for _, v := range latest {
		tag, e := job.tx.Exec(job, "INSERT INTO fcboard_invites VALUES($1,$2,$3,$4,$4,true,$5) ON CONFLICT DO NOTHING", job.data.Source, v.ID, job.accounts[v.User], v.Code, v)
		if e != nil {
			return e
		}
		if tag.RowsAffected() != 1 {
			job.report.issue(v.ID, "duplicate_invite")
			continue
		}
		job.report.InviteCodes++
	}
	if job.data.DataOnly {
		return job.archiveReferralHistory()
	}
	return job.importReferralHistory(parents)
}

func (job *fcImport) importReferralHistory(parents map[int64]int64) error {
	g := job.data.Community
	byNumber := map[string]FCBoardOrder{}
	orders := map[int64]FCBoardOrder{}
	total := map[string]int64{}
	job.shares = map[string]FCBoardShare{}
	job.bypass = map[string]bool{}
	for _, o := range job.data.Finance.Orders {
		byNumber[o.Number] = o
		orders[o.ID] = o
		if o.RebateStatus == 1 || (o.Status == 3 || o.Status == 4) && o.RebateStatus == 0 && (o.Rebate > 0 || o.Actual > 0) {
			job.report.issue(o.ID, "commission_not_settled")
		}
	}
	for _, v := range g.Shares {
		o, ok := byNumber[v.Number]
		beneficiary := false
		// FC-Board's distributed commission visits at most three ancestors.
		payee := o.Inviter
		for i := 0; i < 3 && payee != 0; i++ {
			if payee == v.User {
				beneficiary = true
				break
			}
			payee = parents[payee]
		}
		if !ok || !beneficiary || o.RebateStatus != 2 || o.Status != 3 && o.Status != 4 || v.Buyer != o.User || v.User == v.Buyer || v.Basis != o.Amount ||
			v.Amount < 0 || v.Amount > v.Basis-total[v.Number] || v.Created < o.Created || v.Created > job.data.Captured {
			job.report.issue(v.ID, "commission_history_conflict")
			continue
		}
		if e := job.archiveBenefit("share", v.ID, v.User, v); e != nil {
			return e
		}
		job.shares[fmt.Sprintf("commission_log:%d", v.ID)] = v
		total[v.Number] += v.Amount
		job.report.Shares++
	}
	for _, o := range byNumber {
		if total[o.Number] != o.Actual {
			job.report.issue(o.ID, "commission_breakdown_mismatch")
		}
	}
	if !job.data.DataOnly {
		// FC-Board may route the credit directly to the balance wallet while also
		// logging commission_income with unchanged commission before/after. Require
		// a matching balance posting before treating the second entry as a memo.
		wallet := map[string]bool{}
		posted := map[string]bool{}
		for _, v := range job.data.Finance.Entries {
			if !strings.HasPrefix(v.Key, "commission_log:") {
				continue
			}
			share, ok := job.shares[v.Key]
			if !ok || v.User != share.User || v.Amount != share.Amount || v.Number != share.Number || orders[v.Order].Number != v.Number {
				job.report.issue(v.ID, "commission_posting_conflict")
				continue
			}
			switch {
			case v.Pocket == "commission" && v.Status == "completed" && v.Event == "commission_income":
				posted[v.Key] = true
			case v.Pocket == "balance" && v.Status == "completed" && v.Event == "referral_reward":
				wallet[v.Key] = true
			default:
				job.report.issue(v.ID, "invalid_share_posting")
			}
		}
		// The old settlement writes a commission receipt even for a payout
		// credited directly to the wallet. An opening amount alone cannot prove it.
		for k, v := range job.shares {
			if v.Amount > 0 && !posted[k] {
				job.report.issue(v.ID, "missing_commission_receipt")
			}
		}
		for _, v := range job.data.Finance.Entries {
			if v.Pocket != "commission" || v.Status != "completed" || !wallet[v.Key] {
				continue
			}
			if v.Event != "commission_income" || v.Before == nil || v.After == nil || *v.Before != *v.After {
				job.report.issue(v.ID, "commission_double_credit")
				continue
			}
			job.bypass[v.Key] = true
		}
	}
	seen := map[string]bool{}
	for _, v := range g.Rewards {
		if v.State == "pending" {
			job.report.issue(v.ID, "reward_not_settled")
			continue
		}
		if seen[v.Key] || v.Key == "" || !fcText(v.Key, 240) || v.Buyer != 0 && job.accounts[v.Buyer] == "" || v.Order != 0 && orders[v.Order].ID == 0 ||
			v.Value < 0 || v.Value > fcMaxValue || v.Created <= 0 || v.Created > job.data.Captured || v.Granted < 0 || v.Granted > job.data.Captured ||
			v.State != "granted" && v.State != "reversed" && v.State != "rejected" {
			job.report.issue(v.ID, "invalid_referral_reward")
			continue
		}
		switch v.Kind {
		case "balance", "commission_balance", "level", "effective_invite", "traffic", "duration":
		default:
			job.report.issue(v.ID, "reward_type_unknown")
			continue
		}
		seen[v.Key] = true
		if e := job.archiveBenefit("reward", v.ID, v.User, v); e != nil {
			return e
		}
		job.report.Rewards++
	}
	return nil
}
func (s *Server) fcInvitations(w http.ResponseWriter, r *http.Request, a fcAccount) {
	var main string
	var count, history, pending, rate, created int64
	err := s.DB.QueryRow(r.Context(), `SELECT CASE WHEN a.promoter_disabled THEN '' ELSE a.invite_code END,
 (SELECT count(*) FROM accounts WHERE inviter=a.id),
 (SELECT coalesce(sum(net),0)::bigint FROM reward_history WHERE payee=a.id AND settled>0 AND NOT cancelled),
 (SELECT coalesce(sum(net),0)::bigint FROM referral_rewards WHERE payee=a.id AND settled=0 AND NOT cancelled),
 CASE WHEN a.referral_override THEN a.referral_bp ELSE p.bp END,
 coalesce((SELECT (original->>'created_at')::bigint FROM fcboard_invites WHERE code=a.invite_code AND account_id=a.id),0)
 FROM accounts a CROSS JOIN referral_policy p WHERE a.id=$1`, a.ID).
		Scan(&main, &count, &history, &pending, &rate, &created)
	if err != nil {
		fcFailure(w, 503, "暂时无法读取邀请记录")
		return
	}
	codes := []map[string]any{}
	if main != "" {
		codes = append(codes, map[string]any{"code": main, "status": 0, "created_at": created})
	}
	fcData(w, map[string]any{"codes": codes, "site_url": s.fcMemberPortal(r), "stat": []any{count, history, pending, float64(rate) / 100, a.Commission}})
}

// Serve the original, account-scoped history. Never expose a digest, a
// complete card code, an internal memo or another beneficiary of the order.
func (s *Server) fcBenefitHistory(w http.ResponseWriter, r *http.Request, a fcAccount, path string) {
	q := r.URL.Query()
	current, _ := strconv.Atoi(q.Get("current"))
	current = min(100000000, max(1, current))
	size, _ := strconv.Atoi(q.Get("page_size"))
	size = max(10, min(100, size))
	source := `SELECT legacy_id id,(original->>'created_at')::bigint at,
      (original-'user_id'-'invite_user_id')||jsonb_build_object('commission_status',2) item
      FROM fcboard_benefits WHERE account_id=$1 AND kind='share' AND (original->>'get_amount')::bigint>0`
	if path == "giftcard/redemptions" {
		size, _ = strconv.Atoi(q.Get("pageSize"))
		if size == 0 {
			size = 10
		}
		size = max(1, min(50, size))
		source = `SELECT b.legacy_id id,(b.original->>'redeemed_at')::bigint at,
         jsonb_build_object('id',b.legacy_id,'giftcard_name',b.original->>'name_snapshot','code_masked','****'||(c.original->>'suffix'),
         'type',b.original->'type','value',b.original->'value','plan_id',b.original->'plan_id',
         'plan_name',p.original->>'name','redeemed_at',b.original->'redeemed_at') item
         FROM fcboard_benefits b JOIN fcboard_cards c ON c.source=b.source AND c.legacy_id=(b.original->>'giftcard_id')::bigint
         LEFT JOIN fcboard_plans p ON p.source=b.source AND p.legacy_id=(b.original->>'plan_id')::bigint
         WHERE b.account_id=$1 AND b.kind='redemption'`
	} else if path == "invite/ledger" || q.Get("format") == "ledger" {
		source = `SELECT f.legacy_id id,(f.original->>'created_at')::bigint at,
          (f.original-'user_id'-'source_key'-'order_id')||jsonb_build_object('get_amount',f.original->'amount',
            'order_amount',coalesce(o.original->'total_amount','0'::jsonb),'commission_status',CASE WHEN f.original->>'status'='completed' THEN 2 ELSE 0 END) item
          FROM fcboard_postings f LEFT JOIN fcboard_orders o ON o.source=f.source AND o.legacy_id=(f.original->>'order_id')::bigint
          WHERE f.account_id=$1 AND f.pocket='commission'`
		switch q.Get("type") {
		case "income":
			source += ` AND f.original->>'type' IN ('commission_income','reward_income')`
		case "transfer":
			source += ` AND f.original->>'type'='transfer_out'`
		case "withdrawal":
			source += ` AND f.original->>'type' IN ('withdrawal','withdrawal_refund')`
		case "reversal":
			source += ` AND f.original->>'type'='commission_reversal'`
		}
	}
	var v []map[string]any
	var total int64
	err := s.DB.QueryRow(r.Context(), `WITH owned AS (`+source+`), page AS (
        SELECT * FROM owned ORDER BY at DESC,id DESC LIMIT $2 OFFSET $3)
        SELECT (SELECT count(*) FROM owned),coalesce(jsonb_agg(item ORDER BY at DESC,id DESC),'[]'::jsonb) FROM page`,
		a.ID, size, int64(current-1)*int64(size)).Scan(&total, &v)
	if err != nil {
		fcFailure(w, 503, "暂时无法读取记录")
		return
	}
	fcJSON(w, 200, map[string]any{"data": v, "total": total, "current": current, "pageSize": size})
}

// Preserve original allocations independently of today's referral tree.
// Materialize only receipts still attributable to both members and the order.
func linkedReceipts(x *FCBoardSnapshot) map[int64]bool {
	users := map[int64]bool{}
	for _, u := range x.Users {
		users[u.ID] = true
	}
	buyers := map[string]int64{}
	for _, o := range x.Finance.Orders {
		if (o.Status == 3 || o.Status == 4) && o.RebateStatus == 2 {
			buyers[o.Number] = o.User
		}
	}
	linked := map[int64]bool{}
	for _, v := range x.Community.Shares {
		if users[v.User] && users[v.Buyer] && v.Buyer != v.User && buyers[v.Number] == v.Buyer {
			linked[v.ID] = true
		}
	}
	return linked
}

func (job *fcImport) archiveReferralHistory() error {
	x := job.data
	archive := func(kind string, n int64, v any) error {
		_, err := job.tx.Exec(job, "INSERT INTO fcboard_referral_archive(source,kind,legacy_id,original) VALUES($1,$2,$3,$4)", x.Source, kind, n, v)
		return err
	}
	for _, v := range x.Community.Shares {
		if v.ID <= 0 || v.Amount < 0 || v.Basis < 0 || v.Created <= 0 || v.Created > x.Captured {
			job.report.issue(v.ID, "invalid_share")
			continue
		}
		if err := archive("share", v.ID, v); err != nil {
			return err
		}
		job.report.Shares++
	}
	for _, v := range x.Community.Rewards {
		if v.State == "pending" {
			job.report.issue(v.ID, "reward_not_settled")
			continue
		}
		if v.ID <= 0 || v.Value < 0 || v.Created <= 0 || v.Created > x.Captured || v.State != "granted" && v.State != "reversed" && v.State != "rejected" {
			job.report.issue(v.ID, "invalid_referral_reward")
			continue
		}
		if err := archive("reward", v.ID, v); err != nil {
			return err
		}
		job.report.Rewards++
	}
	return nil
}
