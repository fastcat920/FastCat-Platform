package control

import (
	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/pricing"
	"fmt"
	"github.com/jackc/pgx/v5"
	"regexp"
	"sort"
	"strings"
)

type FCBoardFinance struct {
	Currency string          `json:"currency"`
	Orders   []FCBoardOrder  `json:"orders"`
	Wallets  []FCBoardWallet `json:"wallets"`
	Entries  []FCBoardEntry  `json:"entries"`
}
type FCBoardOrder struct {
	ID           int64   `json:"id"`
	User         int64   `json:"user_id"`
	Number       string  `json:"trade_no"`
	Reference    string  `json:"callback_no"`
	Payment      int64   `json:"payment_id"`
	Type         int     `json:"type"`
	Status       int     `json:"status"`
	Plan         int64   `json:"plan_id"`
	Period       string  `json:"period"`
	Amount       int64   `json:"total_amount"`
	Fee          int64   `json:"handling_amount"`
	Discount     int64   `json:"discount_amount"`
	Coupon       int64   `json:"coupon_discount_amount"`
	Flash        int64   `json:"flash_sale_discount_amount"`
	Credit       int64   `json:"surplus_amount"`
	Returned     int64   `json:"refund_amount"`
	Balance      int64   `json:"balance_amount"`
	Sources      []int64 `json:"surplus_order_ids"`
	Inviter      int64   `json:"invite_user_id"`
	RebateStatus int     `json:"commission_status"`
	Rebate       int64   `json:"commission_balance"`
	Actual       int64   `json:"actual_commission_balance"`
	Created      int64   `json:"created_at"`
	Paid         int64   `json:"paid_at"`
	Updated      int64   `json:"updated_at"`
}
type FCBoardWallet struct {
	User              int64 `json:"user_id"`
	Balance           int64 `json:"balance"`
	Commission        int64 `json:"commission"`
	InitialBalance    int64 `json:"initial_balance"`
	InitialCommission int64 `json:"initial_commission"`
}
type FCBoardEntry struct {
	ID      int64  `json:"id"`
	User    int64  `json:"user_id"`
	Pocket  string `json:"pocket"`
	Event   string `json:"type"`
	Key     string `json:"source_key"`
	Status  string `json:"status"`
	Order   int64  `json:"order_id"`
	Number  string `json:"trade_no"`
	Amount  int64  `json:"amount"`
	Before  *int64 `json:"balance_before"`
	After   *int64 `json:"balance_after"`
	Created int64  `json:"created_at"`
}

var fcTrade = regexp.MustCompile(`^[A-Za-z0-9_-]{1,36}$`)
var fcMonths = map[string]int{"month_price": 1, "quarter_price": 3, "half_year_price": 6, "year_price": 12, "two_year_price": 24, "three_year_price": 36, "onetime_price": 0, "reset_price": 0, "deposit": 0}

func (job *fcImport) quoteFC(o FCBoardOrder) (api.Quote, bool) {
	var q api.Quote
	months, known := fcMonths[o.Period]
	if !known || o.Type < 1 || o.Type > 3 && o.Type != 4 && o.Type != 9 || (o.Period == "deposit") != (o.Type == 9) || (o.Period == "reset_price") != (o.Type == 4) || o.ID < 1 || !fcTrade.MatchString(o.Number) || o.Created <= 0 || o.Created > o.Updated || o.Updated > job.data.Captured ||
		o.Payment < 0 || o.Plan < 0 || len(o.Reference) > 255 || strings.ContainsAny(o.Reference, "\x00\r\n") ||
		o.RebateStatus < 0 || o.RebateStatus > 3 || o.Inviter != 0 && (o.Inviter == o.User || !job.data.DataOnly && job.accounts[o.Inviter] == "") ||
		o.Sources == nil || o.Status < 2 || o.Status > 4 {
		return q, false
	}
	if o.Status == 2 {
		if o.Paid != 0 || o.Reference != "" {
			return q, false
		}
	} else if (o.Paid != 0 || !job.data.DataOnly) && o.Paid < o.Created || o.Paid > o.Updated || o.Amount > 0 && o.Payment > 0 && o.Reference == "" {
		return q, false
	}
	for _, a := range []int64{o.Amount, o.Balance, o.Fee, o.Discount, o.Coupon, o.Flash, o.Credit, o.Returned, o.Rebate, o.Actual} {
		if a < 0 || a > pricing.MaxAmount {
			return q, false
		}
	}
	if o.Flash+o.Coupon > o.Discount || o.Returned > o.Credit || o.Returned > 0 && (o.Amount > 0 || o.Balance > 0) {
		return q, false
	}
	// FC-Board's refund_amount is the unused portion of change credit
	// returned to the wallet. Provider refunds are a separate operation.
	q = api.Quote{Kind: "legacy", Action: "purchase", Months: months, Version: "fcboard-history",
		Balance: o.Balance, Payable: o.Amount, Final: o.Amount + o.Balance, Activity: o.Flash, Coupon: o.Coupon,
		Member: o.Discount - o.Coupon - o.Flash, Credit: o.Credit - o.Returned, Returned: o.Returned}
	q.Original = q.Final + q.Credit + o.Discount
	if months > 0 {
		q.Monthly = q.Final / int64(months)
	}
	if o.Period == "deposit" {
		q.Action = "deposit"
		q.Kind = "deposit"
	} else {
		p, ok := job.plans[o.Plan]
		if !ok {
			return q, false
		}
		q.Plan = job.planKeys[p.ID]
		q.PlanName = p.Name
		q.PlanNameEN = p.English
		if o.Period == "reset_price" {
			q.Action = "reset"
			q.Kind = "reset"
		}
	}
	return q, true
}

func (job *fcImport) importFinance() error {
	v := job.data.Finance
	if v == nil {
		return nil
	}
	r := job.report
	if v.Currency != "CNY" || v.Orders == nil || v.Wallets == nil || v.Entries == nil || job.data.Rights == nil {
		r.issue(0, "unverified_financial_scope")
		return nil
	}
	orders := map[int64]FCBoardOrder{}
	numbers := map[string]int64{}
	receipts := map[string]bool{}
	ambiguous := ambiguousReferences(job.data)
	for _, o := range v.Orders {
		if o.ID >= fcMaxValue {
			r.issue(o.ID, "invalid_order_id")
			continue
		}
		if !job.data.DataOnly && pendingCommission(o) {
			r.issue(o.ID, "commission_not_settled")
			continue
		}
		if o.Status == 0 || o.Status == 1 {
			r.OpenPayments++
			r.issue(o.ID, "payment_still_in_flight")
			continue
		}
		quote, ok := job.quoteFC(o)
		if !ok || orders[o.ID].ID > 0 || job.accounts[o.User] == "" || numbers[o.Number] != 0 {
			r.issue(o.ID, "invalid_or_duplicate_order")
			continue
		}
		reference := o.Reference
		if ambiguous[o.ID] {
			reference = ""
		}
		if o.Payment > 0 && reference != "" {
			key := fmt.Sprintf("%d/%s", o.Payment, o.Reference)
			if receipts[key] {
				r.issue(o.ID, "duplicate_provider_reference")
				continue
			}
			receipts[key] = true
		}
		state := "paid"
		if o.Status == 2 {
			state = "cancelled"
		} else if o.Payment > 0 {
			if r.Paid > fcMaxValue-o.Amount-o.Fee {
				r.issue(o.ID, "paid_overflow")
				continue
			}
			r.Paid += o.Amount + o.Fee
		}
		oid := id()
		tag, err := job.tx.Exec(job, `INSERT INTO orders(id,account_id,op_key,request_hash,quote,status,created,expires,paid,order_no)
            VALUES($1,$2,'history:'||$1,$3,$4,$5,$6,$7,nullif($8::bigint,0),$9) ON CONFLICT DO NOTHING`,
			oid, job.accounts[o.User], digest(o), quote, state, o.Created, o.Updated, o.Paid, o.Number)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			r.issue(o.ID, "existing_order_number")
			continue
		}
		if _, err = job.tx.Exec(job, `INSERT INTO fcboard_orders(source,legacy_id,order_id,original,payment_id,reference,charged,credited)
            VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, job.data.Source, o.ID, oid, o, o.Payment, reference, o.Amount+o.Fee, o.Status == 4); err != nil {
			return err
		}
		orders[o.ID] = o
		numbers[o.Number] = o.ID
		r.Orders++
		if o.Status == 4 {
			r.Credited++
		}
	}
	// Preserve existing orders and their transaction numbers when a legacy
	// admin number takes precedence. No preview consumes a sequence value.
	if _, err := job.tx.Exec(job, `WITH displaced AS (
 SELECT n.order_id,greatest((SELECT max(number) FROM order_numbers),
  (SELECT max(legacy_id) FROM fcboard_orders WHERE source=$1))+row_number() OVER(ORDER BY n.number) AS new_number
 FROM order_numbers n JOIN fcboard_orders f ON f.source=$1 AND f.legacy_id=n.number)
 UPDATE order_numbers n SET number=d.new_number FROM displaced d WHERE n.order_id=d.order_id`, job.data.Source); err != nil {
		return err
	}
	if _, err := job.tx.Exec(job, `INSERT INTO order_numbers(order_id,number)
 SELECT order_id,legacy_id FROM fcboard_orders WHERE source=$1`, job.data.Source); err != nil {
		return err
	}
	applied := map[int64]bool{}
	for _, o := range v.Orders {
		if o.Status != 3 && o.Status != 4 {
			continue
		}
		for _, n := range o.Sources {
			prev := orders[n]
			if prev.ID == 0 || prev.User != o.User || n == o.ID || prev.Paid > o.Paid && (o.Paid != 0 || !job.data.DataOnly) || prev.Status != 4 || applied[n] || prev.ID >= o.ID {
				r.issue(o.ID, "invalid_or_reused_credit_source")
			}
			applied[n] = true
		}
		if !job.data.DataOnly && o.Credit > 0 && len(o.Sources) == 0 {
			r.issue(o.ID, "credit_source_missing")
		}
	}
	for _, o := range v.Orders {
		if o.Status == 4 && !applied[o.ID] {
			r.issue(o.ID, "orphan_credited_order")
		}
	}
	if len(r.Issues) > 0 {
		return nil
	}
	return job.importWallets(v, orders)
}

// Do not replay paid orders or promotions. Reconstruct only audited ledger
// postings, reconcile both independent pockets, and set each balance once.
func (job *fcImport) importWallets(v *FCBoardFinance, orders map[int64]FCBoardOrder) error {
	if job.data.DataOnly {
		// The old wallet totals already include every settled posting. Keep the
		// source IDs and amounts for audit, even for removed historical accounts.
		for _, row := range v.Entries {
			if row.Status == "pending" || row.Status == "processing" {
				job.report.issue(row.ID, "posting_in_flight")
				continue
			}
			if row.ID <= 0 || row.User < 0 || row.Created <= 0 || row.Created > job.data.Captured || row.Key == "" || row.Pocket != "commission" && row.Pocket != "balance" {
				job.report.issue(row.ID, "invalid_posting")
			}
		}
		if len(job.report.Issues) > 0 {
			return nil
		}
		n, err := job.tx.CopyFrom(job, pgx.Identifier{"fcboard_ledger_archive"}, []string{"source", "legacy_user", "pocket", "legacy_id", "source_key", "original"}, pgx.CopyFromSlice(len(v.Entries), func(i int) ([]any, error) {
			row := v.Entries[i]
			return []any{job.data.Source, row.User, row.Pocket, row.ID, row.Key, row}, nil
		}))
		if err != nil {
			return err
		}
		job.report.ArchivedEntries = int(n)
		copyFinance := *v
		copyFinance.Entries = nil
		v = &copyFinance
	}
	type pocket struct {
		user int64
		kind string
	}
	type account struct{ total, running int64 }
	// Opening entries are as of the first known ledger timestamp. No synthetic
	// 1970 dates, transaction fees, or replay of prior customer activity.
	starts := map[pocket]int64{}
	for _, entry := range v.Entries {
		key := pocket{entry.User, entry.Pocket}
		if starts[key] == 0 || starts[key] > entry.Created {
			starts[key] = entry.Created
		}
	}
	amounts := map[pocket]*account{}
	r := job.report
	post := func(p pocket, delta, after int64, kind, ref string, at int64) error {
		if delta == 0 {
			return nil
		}
		_, e := job.tx.Exec(job, `INSERT INTO money_ledger(account_id,pocket,delta,after_value,event,reference,created)
         VALUES($1,$2,$3,$4,$5,$6,$7)`, job.accounts[p.user], p.kind, delta, after, kind, ref, at)
		return e
	}
	for _, w := range v.Wallets {
		if job.accounts[w.User] == "" || amounts[pocket{w.User, "balance"}] != nil {
			r.issue(w.User, "unknown_or_duplicate_wallet")
			continue
		}
		for _, money := range []struct {
			kind             string
			initial, current int64
		}{{"balance", w.InitialBalance, w.Balance}, {"commission", w.InitialCommission, w.Commission}} {
			p := pocket{w.User, money.kind}
			if job.data.DataOnly {
				money.initial = money.current
			}
			if money.initial < 0 || money.current < 0 || money.initial > fcMaxValue || money.current > fcMaxValue {
				r.issue(w.User, "invalid_wallet_amount")
				continue
			}
			amounts[p] = &account{money.current, money.initial}
			at := starts[p]
			if at == 0 {
				at = job.data.Captured
			}
			if e := post(p, money.initial, money.initial, "history_opening", job.data.Source, at); e != nil {
				return e
			}
		}
	}
	rows := append([]FCBoardEntry{}, v.Entries...)
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Created != rows[j].Created {
			return rows[i].Created < rows[j].Created
		}
		return rows[i].ID < rows[j].ID
	})
	for _, l := range rows {
		p := pocket{l.User, l.Pocket}
		a := amounts[p]
		if l.ID <= 0 || a == nil || l.Created <= 0 || l.Created > job.data.Captured || !fcName.MatchString(l.Event) || l.Key == "" || len(l.Key) > 160 ||
			l.Amount > fcMaxValue || l.Amount < -fcMaxValue || l.Order < 0 || l.Status == "" {
			r.issue(l.ID, "invalid_posting")
			continue
		}
		if l.Order > 0 {
			o := orders[l.Order]
			if o.ID == 0 || l.Number != "" && l.Number != o.Number || o.User != l.User && (l.Pocket != "commission" || o.Inviter != l.User) && job.shares[l.Key].User != l.User {
				r.issue(l.ID, "posting_order_mismatch")
				continue
			}
		}
		tag, e := job.tx.Exec(job, `INSERT INTO fcboard_postings(source,account_id,pocket,legacy_id,source_key,original)
           VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT DO NOTHING`, job.data.Source, job.accounts[l.User], l.Pocket, l.ID, l.Key, l)
		if e != nil {
			return e
		}
		if tag.RowsAffected() != 1 {
			r.issue(l.ID, "duplicate_posting")
			continue
		}
		switch l.Status {
		case "pending", "processing":
			r.HeldEntries++
			r.issue(l.ID, "posting_in_flight")
			continue
		case "cancelled", "canceled", "failed", "invalid":
			continue
		case "completed":
		default:
			r.issue(l.ID, "unmapped_posting_state")
			continue
		}
		if l.Pocket == "commission" && job.bypass[l.Key] {
			if l.Before == nil || *l.Before != a.running {
				r.issue(l.ID, "commission_memo_mismatch")
			}
			continue
		}
		if l.Before != nil && *l.Before != a.running || l.After != nil && *l.After != a.running+l.Amount ||
			a.running+l.Amount < 0 || a.running+l.Amount > fcMaxValue {
			r.issue(l.ID, "posting_balance_mismatch")
			continue
		}
		a.running += l.Amount
		if e = post(p, l.Amount, a.running, "history_"+l.Event, fmt.Sprintf("%s:%d", job.data.Source, l.ID), l.Created); e != nil {
			return e
		}
		r.Ledger++
	}
	for _, u := range job.data.Users {
		bal, comm := amounts[pocket{u.ID, "balance"}], amounts[pocket{u.ID, "commission"}]
		if bal == nil || comm == nil || bal.running != bal.total || comm.running != comm.total ||
			r.Bank > fcMaxValue-bal.total || r.Commission > fcMaxValue-comm.total {
			r.issue(u.ID, "wallet_reconciliation_failed")
			continue
		}
		if _, e := job.tx.Exec(job, "UPDATE accounts SET balance=$1,commission=$2 WHERE id=$3", bal.total, comm.total, job.accounts[u.ID]); e != nil {
			return e
		}
		r.Bank += bal.total
		r.Commission += comm.total
	}
	return nil
}

// A repeated gateway placeholder cannot identify a receipt. Preserve it only
// in the original order JSON, never in the unique provider lookup.
func ambiguousReferences(x *FCBoardSnapshot) map[int64]bool {
	if !x.DataOnly {
		return nil
	}
	seen := map[string]int64{}
	dup := map[int64]bool{}
	for _, o := range x.Finance.Orders {
		if o.Payment <= 0 || o.Reference == "" {
			continue
		}
		key := fmt.Sprintf("%d/%s", o.Payment, o.Reference)
		if n, ok := seen[key]; ok {
			dup[n] = true
			dup[o.ID] = true
		}
		seen[key] = o.ID
	}
	return dup
}
