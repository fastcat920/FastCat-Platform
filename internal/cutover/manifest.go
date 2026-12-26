// Package cutover handles offline exports. Neither the clients nor the
// normal control service import it or connect to a previous deployment.
package cutover

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/mail"
	"regexp"
	"strings"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/media"
	"fastcat.local/platform/internal/operations"
	"fastcat.local/platform/internal/pricing"
	"fastcat.local/platform/internal/strictjson"
	"golang.org/x/crypto/bcrypt"
)

const Format = "fastcat.handoff.v1"
const MaxSize = 32 << 20
const maxMoney = int64(1_000_000_000_000)
const maxTime = int64(253402300799)

var (
	ErrManifest = errors.New("invalid export")
	ErrMismatch = errors.New("reconciliation failed")
	ErrHold     = errors.New("not safe to switch")
	ErrState    = errors.New("unexpected ownership or receipt")
	code        = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)
	digest      = regexp.MustCompile(`^[a-f0-9]{64}$`)
	bcryptForm  = regexp.MustCompile(`^\$2[aby]\$1[01234]\$[./A-Za-z0-9]{53}$`)
)

// Export is the offline interchange format. Preserve only explicitly mapped
// fields. Times are Unix seconds, money CNY cents, traffic bytes.
// Source IDs must be stable pseudonyms, never tokens or subscription URLs.
type Export struct {
	Format    string             `json:"format"`
	Batch     string             `json:"batch"`
	AsOf      int64              `json:"as_of"`
	Currency  string             `json:"currency"`
	Plans     []Plan             `json:"plans"`
	Accounts  []Member           `json:"accounts"`
	Articles  []api.Article      `json:"articles"`
	Resources []api.ResourceSpec `json:"resources"`
	// Legacy routes without a first-party equivalent must be explicitly resolved.
	Unmapped []string `json:"unmapped"`
}
type Plan struct {
	Old   string          `json:"old"`
	Item  api.CatalogItem `json:"item"`
	Lines []Line          `json:"lines"`
}
type Line struct {
	Old    string `json:"old"`
	Target string `json:"target"`
}
type Member struct {
	SourceLines *[]string        `json:"source_lines,omitempty"`
	ID          string           `json:"id"`
	Wave        int              `json:"wave"`
	Email       string           `json:"email"`
	Credential  string           `json:"bcrypt"`
	Suspended   bool             `json:"suspended"`
	Plan        string           `json:"plan"`
	Expires     int64            `json:"expires"`
	ResetAt     int64            `json:"reset_at"`
	Period      int64            `json:"period"`
	Used        int64            `json:"used"`
	Balance     int64            `json:"balance"`
	Commission  int64            `json:"commission"`
	MemberBP    int64            `json:"member_bp"`
	ReferralBP  int64            `json:"referral_bp"`
	AllOrders   bool             `json:"all_orders"`
	InviteCode  string           `json:"invite_code"`
	Inviter     string           `json:"inviter,omitempty"`
	Devices     []Device         `json:"devices"`
	Ledger      []api.Entry      `json:"ledger"`
	Orders      []api.Order      `json:"orders"`
	Coupons     []Coupon         `json:"coupons"`
	Gifts       []Gift           `json:"gifts"`
	Withdrawals []api.Withdrawal `json:"withdrawals"`
	History     []Event          `json:"history"`
}

// Only inventory is retained. A new application must enroll a new key.
type Device struct {
	Old     string `json:"old"`
	Label   string `json:"label"`
	Revoked bool   `json:"revoked"`
}
type Coupon struct {
	Data api.Coupon `json:"data"`
	Used string     `json:"used_by,omitempty"`
}

// Only previously redeemed gifts. Outstanding vouchers must be settled or
// reissued after revoking them at the original issuer.
type Gift struct {
	Hash     string `json:"hash"`
	Amount   int64  `json:"amount"`
	Expires  int64  `json:"expires"`
	Redeemed bool   `json:"redeemed"`
}
type Event struct {
	ID     string `json:"id"`
	Staff  bool   `json:"staff"`
	Text   string `json:"text"`
	At     int64  `json:"at"`
	Photo  []byte `json:"photo,omitempty"`
	SHA256 string `json:"sha256,omitempty"`
}

type Summary struct {
	Digest      string `json:"digest"`
	Accounts    int    `json:"accounts"`
	Waves       int    `json:"waves"`
	Wallet      int64  `json:"balance_cents"`
	Commissions int64  `json:"commission_cents"`
	Traffic     int64  `json:"bytes"`
	Devices     int    `json:"historical_devices"`
	Orders      int    `json:"orders"`
	Paid        int64  `json:"paid_cents"`
	Coupons     int    `json:"coupons"`
	Gifts       int    `json:"gifts"`
	Withdrawals int    `json:"withdrawals"`
	Messages    int    `json:"messages"`
	Images      int    `json:"images"`
}

func Parse(raw []byte) (Export, Summary, error) {
	var x Export
	if err := strictjson.Decode(raw, &x, MaxSize); err != nil {
		return Export{}, Summary{}, ErrManifest
	}
	s, e := x.Check()
	return x, s, e
}
func fingerprint(obj any) string {
	raw, err := json.Marshal(obj)
	if err != nil {
		panic(err)
	}
	return api.Hash(raw)
}
func mapped(kind, old string) string {
	return api.Hash([]byte("fastcat.handoff/v1\x00" + kind + "\x00" + old))[:48]
}
func validTime(v int64) bool { return v >= 0 && v <= maxTime }
func text(v string, limit int) bool {
	return len(v) <= limit && v == strings.TrimSpace(v) && v != "" && !strings.ContainsRune(v, 0)
}
func (x Export) Check() (Summary, error) {
	var s Summary
	if x.Format != Format || x.Currency != "CNY" || !code.MatchString(x.Batch) || x.AsOf <= 0 || x.AsOf > time.Now().Unix()+120 || len(x.Plans) == 0 || len(x.Accounts) < 1 || len(x.Accounts) > 50000 {
		return s, ErrManifest
	}
	if len(x.Unmapped) != 0 {
		return s, fmt.Errorf("%w: %d unmapped rules or liabilities", ErrHold, len(x.Unmapped))
	}
	// Never log object contents, credentials, e-mails or support text.
	seen := map[string]bool{}
	claim := func(scope, k string) bool {
		if !code.MatchString(k) || seen[scope+"."+k] {
			return false
		}
		seen[scope+"."+k] = true
		return true
	}
	plans := map[string]bool{}
	targets := map[string]string{}
	for i, p := range x.Plans {
		v := p.Item
		if !claim("plans", p.Old) || !claim("product", v.Plan) || !pricing.ProductValid(v.Product) || !text(v.Name, 160) || v.Devices < 1 || v.Devices > 200 || v.Quota < 1 || len(p.Lines) == 0 {
			return s, fmt.Errorf("%w: plan %d", ErrManifest, i)
		}
		plans[v.Plan] = true
		for _, l := range p.Lines {
			if !code.MatchString(l.Old) || !claim("route."+p.Old, l.Target) || targets[l.Old] != "" && targets[l.Old] != l.Target {
				return s, fmt.Errorf("%w: route in plan %d", ErrManifest, i)
			}
			targets[l.Old] = l.Target
		}
	}
	for _, a := range x.Articles {
		if !claim("article", a.ID) || (a.Kind != "guide" && a.Kind != "reply" && a.Kind != "notice") || !text(a.Title, 180) || !text(a.Body, 4800) || a.Revision < 1 || a.Updated < 1 || a.Updated > x.AsOf {
			return s, fmt.Errorf("%w: article", ErrManifest)
		}
	}
	for _, v := range x.Resources {
		if _, ok := operations.Quote(v, false, x.AsOf); !ok || v.Provider != "manual" {
			return s, fmt.Errorf("%w: resource inventory", ErrManifest)
		}
	}
	waves := map[int]bool{}
	group := map[string]int{}
	parent := map[string]string{}
	for i, a := range x.Accounts {
		if !claim("member", a.ID) || !claim("invite", a.InviteCode) || strings.ToLower(a.InviteCode) != a.InviteCode || len(a.InviteCode) > 48 || a.Wave < 1 || a.Wave > 100 {
			return s, fmt.Errorf("%w: account or wave %d", ErrManifest, i)
		}
		if e := a.check(x.AsOf, plans, claim, &s); e != nil {
			return s, fmt.Errorf("record %d: %w", i, e)
		}
		group[a.ID] = a.Wave
		parent[a.ID] = a.Inviter
		waves[a.Wave] = true
		s.Waves = max(s.Waves, a.Wave)
		s.Accounts++
		if a.Used > 1<<62-s.Traffic {
			return s, ErrManifest
		}
		s.Traffic += a.Used
		s.Wallet += a.Balance
		s.Commissions += a.Commission
		s.Devices += len(a.Devices)
		s.Orders += len(a.Orders)
		s.Gifts += len(a.Gifts)
		s.Coupons += len(a.Coupons)
		s.Messages += len(a.History)
		s.Withdrawals += len(a.Withdrawals)
	}
	review, err := x.ReviewAccess()
	if err != nil {
		return s, err
	}
	if len(review.Issues) > 0 {
		return s, fmt.Errorf("%w: %d account access differences, run review-access", ErrHold, len(review.Issues))
	}
	if e := x.checkReferrals(); e != nil {
		return s, e
	}
	if len(waves) != s.Waves {
		return s, fmt.Errorf("%w: missing wave", ErrManifest)
	}
	// An invitation payout cannot straddle two independently switched writers.
	visited := map[string]bool{}
	for uid := range parent {
		path := map[string]bool{}
		for u := uid; u != ""; u = parent[u] {
			if group[u] != group[uid] || path[u] {
				return s, fmt.Errorf("%w: invitation graph", ErrManifest)
			}
			if visited[u] {
				break
			}
			path[u] = true
		}
		for k := range path {
			visited[k] = true
		}
	}
	raw, e := json.Marshal(x)
	if e != nil || len(raw) > MaxSize {
		return s, ErrManifest
	}
	s.Digest = api.Hash(raw)
	return s, nil
}

func (a Member) check(at int64, plans map[string]bool, claim func(string, string) bool, s *Summary) error {
	addr, e := mail.ParseAddress(a.Email)
	if e != nil || addr.Address != a.Email || strings.ToLower(a.Email) != a.Email || len(a.Email) > 254 || !claim("email", api.Hash([]byte(a.Email))) {
		return fmt.Errorf("%w: email", ErrManifest)
	}
	if !bcryptForm.MatchString(a.Credential) {
		return fmt.Errorf("%w: password reset required", ErrHold)
	}
	if _, e = bcrypt.Cost([]byte(a.Credential)); e != nil {
		return ErrManifest
	}
	if !plans[a.Plan] || !validTime(a.Expires) || !validTime(a.ResetAt) || a.Period < 1 || a.Period > 1<<40 || a.Used < 0 || a.Used > 1<<60 || a.Balance < 0 || a.Commission < 0 || a.Balance > maxMoney || a.Commission > maxMoney || a.MemberBP < 0 || a.MemberBP > 10000 || a.ReferralBP < 0 || a.ReferralBP > 10000 {
		return fmt.Errorf("%w: entitlements", ErrManifest)
	}
	for _, d := range a.Devices {
		if !claim("device", d.Old) || !text(d.Label, 120) {
			return fmt.Errorf("%w: device inventory", ErrManifest)
		}
	}
	totals := map[string]int64{}
	var last int64
	for _, l := range a.Ledger {
		if (l.Pocket != "balance" && l.Pocket != "commission") || !code.MatchString(l.Event) || !claim("ledger."+a.ID+"."+l.Pocket+"."+l.Event, l.Reference) || l.Change == 0 || l.Change < -maxMoney || l.Change > maxMoney || l.After < 0 || l.After > maxMoney || l.Created < 1 || l.Created < last || l.Created > at {
			return fmt.Errorf("%w: ledger", ErrManifest)
		}
		totals[l.Pocket] += l.Change
		if l.After != totals[l.Pocket] {
			return fmt.Errorf("%w: running total", ErrMismatch)
		}
		last = l.Created
	}
	if totals["commission"] != a.Commission || totals["balance"] != a.Balance {
		return fmt.Errorf("%w: wallet", ErrMismatch)
	}
	used := map[string]string{}
	for _, o := range a.Orders {
		if o.State == "pending" {
			return fmt.Errorf("%w: source payment outstanding", ErrHold)
		}
		q := o.Quote
		if !claim("order", o.ID) || o.CheckoutURL != "" || o.Created < 1 || o.Created > at || o.Expires < o.Created || !validTime(o.Expires) || q.Original < 1 || q.Original > pricing.MaxAmount || q.Months < 0 || q.Months > 60 ||
			q.Activity < 0 || q.Coupon < 0 || q.Member < 0 || q.Payable < 0 || q.Balance < 0 || q.Final < 0 || max(q.Activity, q.Coupon, q.Member, q.Payable, q.Balance, q.Final) > q.Original ||
			q.Credit < 0 || q.Credit > q.Original || q.Reused < 0 || q.Reused > q.Balance || q.Returned < 0 || q.Returned > maxMoney ||
			((q.Credit > 0 || q.Returned > 0) && (q.Action != "purchase" || q.Kind != "change" || q.Change == nil || q.Change.Current+q.Change.Future != q.Returned+q.Credit+q.Change.Forfeited)) ||
			q.Final+q.Activity+q.Coupon+q.Member+q.Credit != q.Original || q.Payable+q.Balance != q.Final ||
			(q.Action != "deposit" && (!plans[q.Plan] || !(q.Action == "purchase" && q.Months > 0 || q.Action == "reset" && q.Months == 0))) ||
			(q.Action == "deposit" && (q.Final != q.Payable || q.Original != q.Payable || q.Plan != "" || q.Months != 0)) {
			return fmt.Errorf("%w: order arithmetic or destination", ErrMismatch)
		}
		if o.State == "paid" {
			if o.Paid < o.Created || o.Paid > at {
				return ErrMismatch
			}
			s.Paid += q.Payable
			if q.CouponID != "" {
				if used[q.CouponID] != "" {
					return ErrMismatch
				}
				used[q.CouponID] = o.ID
			}
		} else if (o.State != "cancelled" && o.State != "expired") || o.Paid != 0 {
			return ErrManifest
		}
	}
	coupons := map[string]bool{}
	for _, c := range a.Coupons {
		if !claim("coupon", c.Data.ID) || !pricing.CouponValid(c.Data) || c.Data.Plan != "" && !plans[c.Data.Plan] || used[c.Data.ID] != c.Used {
			return fmt.Errorf("%w: coupon", ErrMismatch)
		}
		coupons[c.Data.ID] = true
	}
	for _, o := range a.Orders {
		if k := o.Quote.CouponID; k != "" && !coupons[k] || k == "" && o.Quote.Coupon > 0 {
			return ErrMismatch
		}
	}
	for _, v := range a.Gifts {
		if !v.Redeemed {
			return fmt.Errorf("%w: outstanding voucher", ErrHold)
		}
		if !digest.MatchString(v.Hash) || !claim("gift", v.Hash) || v.Amount < 1 || v.Amount > pricing.MaxAmount || v.Expires <= 0 || !validTime(v.Expires) {
			return fmt.Errorf("%w: gift", ErrMismatch)
		}
	}
	for _, w := range a.Withdrawals {
		if w.State == "requested" {
			return fmt.Errorf("%w: outstanding withdrawal", ErrHold)
		}
		if (w.State != "approved" && w.State != "declined") || !claim("withdrawal", w.ID) || w.Created <= 0 || w.Created > at || w.Amount < 1 || w.Amount > pricing.MaxAmount || !code.MatchString(w.Method) {
			return ErrManifest
		}
	}
	if e := a.matchPostings(); e != nil {
		return e
	}
	last = 0
	for _, m := range a.History {
		if !claim("message", m.ID) || m.At < 1 || m.At < last || m.At > at || len(m.Text) > 2400 || strings.ContainsRune(m.Text, 0) || len(m.Photo) == 0 && !text(m.Text, 2400) {
			return fmt.Errorf("%w: history", ErrManifest)
		}
		if len(m.Photo) > 0 {
			if api.Hash(m.Photo) != m.SHA256 {
				return fmt.Errorf("%w: attachment hash", ErrMismatch)
			}
			if _, e := media.Photo(m.Photo); e != nil {
				return fmt.Errorf("%w: attachment", ErrManifest)
			}
			s.Images++
		} else if m.SHA256 != "" {
			return ErrMismatch
		}
		last = m.At
	}
	return nil
}
