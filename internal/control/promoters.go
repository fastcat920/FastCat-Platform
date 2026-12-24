package control

import (
	"errors"
	"slices"
	"strconv"
	"strings"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/pricing"
	"github.com/jackc/pgx/v5"
)

func validReferral(o api.ReferralOptions) bool {
	return o.CouponID >= 0 && pricing.ValidKinds(o.Kinds) && !slices.Contains(o.Kinds, "reset") &&
		o.Months >= 0 && o.Months <= 120 && o.DelayDays >= 0 && o.DelayDays <= 365 && o.MaxOrders >= 0 && o.MaxOrders <= 10000 &&
		o.Minimum >= 0 && o.Minimum <= pricing.MaxAmount && o.MinWithdrawal >= 0 && o.MinWithdrawal <= pricing.MaxAmount &&
		o.MonthlyCap >= 0 && o.MonthlyCap <= pricing.MaxAmount && o.Inviter.Valid() && o.Invitee.Valid()
}
func (s *Server) referralPolicy(q *request) (any, error) {
	var v api.ReferralPolicy
	if q.r.Method == "GET" {
		e := s.DB.QueryRow(q, "SELECT revision,bp,all_orders,options FROM referral_policy").Scan(&v.Revision, &v.BP, &v.All, &v.Options)
		return v, e
	}
	if q.decode(&v) != nil || v.Revision < 1 || v.BP < 0 || v.BP > 10000 || v.Options != nil && !validReferral(*v.Options) {
		return nil, bad
	}
	e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		var current api.ReferralOptions
		e := tx.QueryRow(q, "SELECT options FROM referral_policy WHERE revision=$1 FOR UPDATE", v.Revision).Scan(&current)
		if errors.Is(e, pgx.ErrNoRows) {
			return conflict
		}
		if e != nil {
			return e
		}
		// A client that predates the extended policy only edits the original fields.
		if v.Options == nil {
			v.Options = &current
		}
		if id := v.Options.CouponID; id > 0 && id != current.CouponID {
			var ok bool
			if e = tx.QueryRow(q, `SELECT EXISTS(SELECT FROM coupon_templates WHERE id=$1 AND config->>'trigger'='referral' AND config->>'enabled'='true')`, id).Scan(&ok); e != nil {
				return e
			}
			if !ok {
				return bad
			}
		}
		return tx.QueryRow(q, `UPDATE referral_policy SET bp=$1,all_orders=$2,options=$3,revision=revision+1 WHERE revision=$4 RETURNING revision`, v.BP, v.All, v.Options, v.Revision).Scan(&v.Revision)
	})
	return v, e
}

func (s *Server) promoterList(q *request) (any, error) {
	var f referralQuery
	if q.decode(&f) != nil || !f.valid() || !slices.Contains([]string{"", "active", "disabled", "custom", "invited", "debt"}, f.State) {
		return nil, bad
	}
	cond, args, e := filterSQL(promoterFields, f.Conditions, []any{strings.TrimSpace(f.Search), f.State, f.Offset})
	if e != nil {
		return nil, e
	}
	rows, e := s.DB.Query(q, `WITH page AS (
 SELECT * FROM accounts a WHERE closed_at=0 AND ($1='' OR strpos(lower(a.email||' '||a.invite_code),lower($1))>0 OR a.member_no::text=$1)
 AND CASE $2::text WHEN 'active' THEN NOT promoter_disabled WHEN 'disabled' THEN promoter_disabled
 WHEN 'custom' THEN referral_override WHEN 'debt' THEN commission_debt>0
 WHEN 'invited' THEN EXISTS(SELECT FROM accounts c WHERE c.inviter=a.id) ELSE true END`+cond+`
 ORDER BY member_no DESC LIMIT 51 OFFSET $3)
 SELECT a.member_bp,a.member_no,a.promoter_revision,a.email,a.invite_code,a.promoter_disabled,a.referral_override,
 CASE WHEN a.referral_override THEN a.referral_bp ELSE r.bp END,CASE WHEN a.referral_override THEN a.all_orders ELSE r.all_orders END,
 i.n,i.valid,a.commission,a.commission_debt,m.pending,m.earned
 FROM page a CROSS JOIN referral_policy r
 CROSS JOIN LATERAL(SELECT count(*) n,count(*) FILTER(WHERE `+validInvitation+`) valid FROM accounts c WHERE c.inviter=a.id)i
 CROSS JOIN LATERAL(SELECT coalesce(sum(net) FILTER(WHERE settled=0),0) pending,coalesce(sum(net) FILTER(WHERE settled>0),0) earned FROM referral_rewards WHERE payee=a.id)m
 ORDER BY a.member_no DESC`, args...)
	if e != nil {
		return nil, e
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[api.Promoter])
}
func (s *Server) promoterEdit(q *request) (any, error) {
	var v api.PromoterEdit
	if q.decode(&v) != nil || v.ID < 1 || v.Revision < 1 || v.BP < 0 || v.BP > 10000 || v.MemberBP != nil && (*v.MemberBP < 0 || *v.MemberBP > 10000) || !slices.Contains([]string{"enable", "disable", "rotate", "rate"}, v.Action) {
		return nil, bad
	}
	e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		tag, e := tx.Exec(q, `UPDATE accounts SET promoter_revision=promoter_revision+1,
 member_bp=CASE WHEN $3='rate' THEN coalesce($7,member_bp) ELSE member_bp END,
 promoter_disabled=CASE $3::text WHEN 'enable' THEN false WHEN 'disable' THEN true ELSE promoter_disabled END,
 invite_code=CASE WHEN $3='rotate' THEN substr(replace(gen_random_uuid()::text,'-',''),1,12) ELSE invite_code END,
 referral_override=CASE WHEN $3='rate' THEN $4 ELSE referral_override END,
 referral_bp=CASE WHEN $3='rate' THEN $5 ELSE referral_bp END,all_orders=CASE WHEN $3='rate' THEN $6 ELSE all_orders END
 WHERE member_no=$1 AND promoter_revision=$2 AND closed_at=0`, v.ID, v.Revision, v.Action, v.Custom, v.BP, v.All, v.MemberBP)
		if e != nil {
			return e
		}
		if tag.RowsAffected() != 1 {
			return conflict
		}
		_, e = tx.Exec(q, "UPDATE audit_events SET target=$2,reason=$3 WHERE id=$1", q.auditID, strconv.FormatInt(v.ID, 10), v.Action)
		return e
	})
	return api.Result{OK: true}, e
}

func (s *Server) myRewards(q *request) (any, error) {
	if q.account == "" {
		return nil, forbidden
	}
	return s.listRewards(q, q.account, referralQuery{})
}
func (s *Server) adminRewards(q *request) (any, error) {
	var f referralQuery
	if q.decode(&f) != nil || !f.valid() {
		return nil, bad
	}
	return s.listRewards(q, "", f)
}
func (s *Server) listRewards(q *request, uid string, f referralQuery) (any, error) {
	limit := 51
	if uid != "" {
		limit = 100
	}
	cond, args, e := filterSQL(rewardFields, f.Conditions, []any{uid, f.From, f.Until, f.State, strings.TrimSpace(f.Search), f.Kind, limit, f.Offset})
	if e != nil {
		return nil, e
	}
	rows, e := s.DB.Query(q, `WITH data AS (
 SELECT coalesce(o.order_no,o.id) number,a.email,CASE WHEN c.closed_at=0 THEN c.email ELSE '' END invited,
 coalesce(o.quote->>'kind','') kind,r.bp,r.basis,r.original,r.net,r.created,r.due,r.settled,
 CASE WHEN r.cancelled THEN 'cancelled' WHEN r.settled=0 THEN 'pending' WHEN r.net<r.original THEN 'adjusted' ELSE 'settled' END state,r.sponsor_bonus
 FROM referral_rewards r JOIN accounts a ON a.id=r.payee JOIN accounts c ON c.id=r.buyer JOIN orders o ON o.id=r.order_id
 WHERE ($1='' OR r.payee=$1) AND r.created>=$2 AND ($3::bigint=0 OR r.created<$3))
 SELECT * FROM data WHERE ($4='' OR state=$4) AND ($5='' OR strpos(lower(email||' '||invited||' '||number),lower($5))>0)
 AND ($6='' OR kind=$6)`+cond+` ORDER BY created DESC,number DESC LIMIT $7 OFFSET $8`, args...)
	if e != nil {
		return nil, e
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (api.RewardRecord, error) {
		v, e := pgx.RowToStructByPos[api.RewardRecord](row)
		if uid != "" {
			v.Order = ""
			v.Email = ""
			v.Invited = maskedInvite(v.Invited)
		}
		return v, e
	})
}

type referralQuery struct {
	browseFilter
	Conditions []filterCondition `json:"conditions"`
}

var promoterFields = map[string]filterColumn{
	"email": {"a.email", "text"}, "code": {"a.invite_code", "text"}, "disabled": {"a.promoter_disabled", "bool"}, "id": {"a.member_no", "number"},
	"commission": {"a.commission", "money"}, "custom": {"a.referral_override", "bool"}, "debt": {"a.commission_debt", "money"},
	"invited": {"SELECT count(*) FROM accounts c WHERE c.inviter=a.id", "number"},
}
var rewardFields = map[string]filterColumn{
	"email": {"email", "text"}, "invited": {"invited", "text"}, "order": {"number", "text"}, "kind": {"kind", "choice"}, "state": {"state", "choice"},
	"net": {"net", "money"}, "base": {"basis", "money"}, "created": {"created", "date"}, "due": {"due", "date"},
}
var invitationFields = map[string]filterColumn{
	"email": {"a.email", "text"}, "invited": {"c.email", "text"}, "created": {"c.registered_at", "date"}, "valid": {validInvitation, "bool"},
}

func (s *Server) invitationLinks(q *request) (any, error) {
	var f referralQuery
	if q.decode(&f) != nil || !f.valid() {
		return nil, bad
	}
	cond, args, e := filterSQL(invitationFields, f.Conditions, []any{f.Offset})
	if e != nil {
		return nil, e
	}
	rows, e := s.DB.Query(q, `SELECT a.email,CASE WHEN c.closed_at=0 THEN c.email ELSE '' END,c.registered_at,`+validInvitation+`,
 coalesce((SELECT sum(r.net) FROM referral_rewards r WHERE r.buyer=c.id AND r.payee=a.id AND r.settled>0),0)
 FROM accounts c JOIN accounts a ON c.inviter=a.id WHERE true`+cond+` ORDER BY c.registered_at DESC,c.id DESC LIMIT 51 OFFSET $1`, args...)
	if e != nil {
		return nil, e
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[api.InvitationLink])
}
func (s *Server) referralOverview(q *request) (any, error) {
	var v api.ReferralOverview
	e := s.DB.QueryRow(q, `SELECT (SELECT count(*) FROM accounts WHERE inviter IS NOT NULL),
 (SELECT count(*) FROM accounts c WHERE inviter IS NOT NULL AND `+validInvitation+`),
 coalesce(sum(net) FILTER(WHERE settled=0),0),coalesce(sum(net) FILTER(WHERE settled>0),0),
 (SELECT coalesce(sum(commission_debt),0) FROM accounts)
 FROM referral_rewards`).Scan(&v.Linked, &v.Valid, &v.Pending, &v.Earned, &v.Debt)
	return v, e
}
