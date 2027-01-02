package api

// All amounts are minor CNY units. Rates are integer basis points (10000=100%).
type Discount struct {
	Type  string `json:"type"`
	Value int64  `json:"value"`
}
type Campaign struct {
	Name        string   `json:"name"`
	From        int64    `json:"from"`
	Until       int64    `json:"until"`
	Discount    Discount `json:"discount"`
	AllowMember bool     `json:"allow_member"`
	AllowCoupon bool     `json:"allow_coupon"`
}
type Price struct {
	Months   int       `json:"months"` // zero is a traffic reset
	Amount   int64     `json:"amount"`
	Campaign *Campaign `json:"campaign,omitempty"`
}
type Product struct {
	Level         int     `json:"level,omitempty"`
	BlockIn       bool    `json:"block_in,omitempty"`
	BlockOut      bool    `json:"block_out,omitempty"`
	NoCredit      bool    `json:"no_credit,omitempty"`
	Plan          string  `json:"plan"`
	Visible       bool    `json:"visible"`
	Renewable     bool    `json:"renewable"`
	Advance       bool    `json:"advance"`
	Description   string  `json:"description"`
	NameEN        string  `json:"name_en,omitempty"`
	DescriptionEN string  `json:"description_en,omitempty"`
	Prices        []Price `json:"prices"`
}

// An estimate excludes old-plan credit and wallet payments. Identifiers,
// balances and reservation tokens belong only to the checkout quote.
type PeriodEstimate struct {
	NotifyID int64  `json:"-"` // Only the authenticated overview uses this to deliver an eligible notice.
	Until    int64  `json:"until,omitempty"`
	Banner   string `json:"banner,omitempty"`
	ShowHome bool   `json:"show_home,omitempty"`
	Bonus    *Bonus `json:"bonus,omitempty"`
	Months   int    `json:"months"`
	Original int64  `json:"original"`
	Total    int64  `json:"total"`
	Monthly  int64  `json:"monthly"`
	Campaign string `json:"campaign,omitempty"`
	Activity int64  `json:"activity"`
	Member   int64  `json:"member"`
	Coupon   int64  `json:"coupon"`
}
type StoreOffer struct {
	Periods []PeriodEstimate `json:"periods"` // shortest purchasable period first
	Lowest  *PeriodEstimate  `json:"lowest,omitempty"`
	Blocked string           `json:"blocked,omitempty"`
}
type PublicPlan struct {
	Bandwidth     int        `json:"bandwidth_mbps,omitempty"`
	Plan          string     `json:"plan"`
	Name          string     `json:"name"`
	Quota         int64      `json:"quota"`
	Devices       int        `json:"devices"`
	Description   string     `json:"description"`
	NameEN        string     `json:"name_en,omitempty"`
	DescriptionEN string     `json:"description_en,omitempty"`
	Offer         StoreOffer `json:"offer"`
}
type CatalogItem struct {
	Bandwidth int `json:"bandwidth_mbps,omitempty"`
	Product
	Offer   *StoreOffer `json:"offer,omitempty"`
	Name    string      `json:"name"`
	Devices int         `json:"devices"`
	Quota   int64       `json:"quota"`
}
type Benefits struct {
	UseDefault bool   `json:"use_default,omitempty"`
	Email      string `json:"email"`
	MemberBP   int64  `json:"member_bp"`
	ReferralBP int64  `json:"referral_bp"`
	AllOrders  bool   `json:"all_orders"`
}
type Coupon struct {
	Plans      []string `json:"plans,omitempty"`
	Kinds      []string `json:"kinds,omitempty"`
	NoCampaign bool     `json:"no_campaign,omitempty"`
	ID         string   `json:"id"`
	Title      string   `json:"title"`
	Plan       string   `json:"plan,omitempty"`
	Periods    []int    `json:"periods,omitempty"`
	Minimum    int64    `json:"minimum"`
	FirstOnly  bool     `json:"first_only"`
	Stackable  bool     `json:"stackable"`
	Discount   Discount `json:"discount"`
	From       int64    `json:"from"`
	Until      int64    `json:"until"`
}
type Award struct {
	Email  string `json:"email"`
	Coupon Coupon `json:"coupon"`
}
type WalletCoupon struct {
	Options []CouponOption `json:"options,omitempty"`
	Blocked string         `json:"blocked,omitempty"`
	Coupon
	State string `json:"state"`
}
type Cart struct {
	Plan   string `json:"plan"`
	Months int    `json:"months"`
	Action string `json:"action"`           // purchase, reset or deposit
	Coupon string `json:"coupon,omitempty"` // empty means automatic, "-" disables coupons
	Mode   string `json:"mode,omitempty"`   // auto, standard, campaign, coupon
	Amount int64  `json:"amount,omitempty"` // wallet deposit
}

// ChangeDetail is an immutable explanation of the previous subscription.
// Sources are receipt numbers, never payment credentials or private ledger IDs.
type ChangeDetail struct {
	Plan         string   `json:"plan"`
	Name         string   `json:"name"`
	NameEN       string   `json:"name_en,omitempty"`
	Expires      int64    `json:"expires"`
	Remaining    int64    `json:"remaining"`
	Quota        int64    `json:"quota"`
	PeriodStart  int64    `json:"period_start"`
	PeriodEnd    int64    `json:"period_end"`
	CurrentCost  int64    `json:"current_cost"`
	Current      int64    `json:"current"`
	Future       int64    `json:"future"`
	FutureMonths int      `json:"future_months"`
	Sources      []string `json:"sources"`
	Method       string   `json:"method"`
	At           int64    `json:"at"`
	Forfeited    int64    `json:"forfeited"`
}
type OrderPolicy struct {
	Revision     int64  `json:"revision"`
	AllowChange  bool   `json:"allow_change"`
	Credit       bool   `json:"credit"`
	Method       string `json:"method"`  // combined or time
	Surplus      string `json:"surplus"` // wallet or cap
	Downgrade    bool   `json:"downgrade"`
	ResetOnRenew bool   `json:"reset_on_renew"`
}
type Quote struct {
	PromotionID       int64         `json:"promotion_id,omitempty"`
	PromotionRevision int64         `json:"promotion_revision,omitempty"`
	Bonus             *Bonus        `json:"bonus,omitempty"`
	CouponTitle       string        `json:"coupon_title,omitempty"`
	PreviousUntil     int64         `json:"previous_until,omitempty"`  // Active period end before a renewal or reset
	EstimatedUntil    int64         `json:"estimated_until,omitempty"` // Final date is recorded at settlement
	PlanName          string        `json:"plan_name,omitempty"`
	PlanNameEN        string        `json:"plan_name_en,omitempty"`
	PlanQuota         int64         `json:"plan_quota,omitempty"`
	Change            *ChangeDetail `json:"change,omitempty"`
	Credit            int64         `json:"credit,omitempty"`   // applied before the ordinary wallet payment
	Returned          int64         `json:"returned,omitempty"` // excess credited to the balance on settlement
	Reused            int64         `json:"reused,omitempty"`   // exchange-funded portion of the wallet payment
	ResetOnRenew      bool          `json:"reset_on_renew,omitempty"`
	Kind              string        `json:"kind,omitempty"` // first, new, renew, change, free, reset, deposit, legacy
	Action            string        `json:"action"`
	Plan              string        `json:"plan"`
	Months            int           `json:"months"`
	Original          int64         `json:"original"`
	Campaign          string        `json:"campaign,omitempty"`
	Activity          int64         `json:"activity"`
	CouponID          string        `json:"coupon_id,omitempty"`
	Coupon            int64         `json:"coupon"`
	Member            int64         `json:"member"`
	Final             int64         `json:"final"`
	Balance           int64         `json:"balance"`
	Payable           int64         `json:"payable"`
	Monthly           int64         `json:"monthly"`
	DiscountBP        int64         `json:"discount_bp"`
	Version           string        `json:"version"`
	ValidUntil        int64         `json:"valid_until"`
}
type Checkout struct {
	Cart           Cart   `json:"cart"`
	Expected       string `json:"expected"`
	Expires        int64  `json:"expires"`
	Key            string `json:"key"`
	AcceptNoCredit bool   `json:"accept_no_credit,omitempty"`
}
type Order struct {
	ServiceUntil int64  `json:"service_until,omitempty"`
	Number       string `json:"order_no,omitempty"` // Display only. ID remains the API and payment identity.
	Refunded     int64  `json:"refunded,omitempty"`
	CheckoutURL  string `json:"checkout_url,omitempty"`
	ID           string `json:"id"`
	State        string `json:"state"`
	Quote        Quote  `json:"quote"`
	Created      int64  `json:"created"`
	Expires      int64  `json:"expires"`
	Paid         int64  `json:"paid,omitempty"`
}
type Payment struct {
	Reference string `json:"reference"`
	Order     string `json:"order"`
	Amount    int64  `json:"amount"`
	Currency  string `json:"currency"`
	Timestamp int64  `json:"timestamp"`
}
type InviteRow struct {
	Email      string `json:"email"` // masked on the server
	Registered int64  `json:"registered,omitempty"`
	Valid      bool   `json:"valid"`
	Closed     bool   `json:"closed,omitempty"`
}
type InvitePage struct {
	Items []InviteRow `json:"items"`
	More  bool        `json:"more"`
}
type InviteQuery struct {
	Page int `json:"page"` // one-based
}

type Wallet struct {
	Pending    int64            `json:"pending_commission,omitempty"`
	Debt       int64            `json:"commission_debt,omitempty"`
	Disabled   bool             `json:"invite_disabled,omitempty"`
	All        bool             `json:"all_orders,omitempty"`
	Policy     *ReferralOptions `json:"invitation,omitempty"`
	Balance    int64            `json:"balance"`
	Commission int64            `json:"commission"`
	Code       string           `json:"invite_code"`
	Invited    int64            `json:"invited"`
	Valid      int64            `json:"valid"`
	MemberBP   int64            `json:"member_bp"`
	ReferralBP int64            `json:"referral_bp"`
}
type Entry struct {
	Pocket    string `json:"pocket"`
	Change    int64  `json:"change"`
	After     int64  `json:"after"`
	Event     string `json:"event"`
	Reference string `json:"reference"`
	Created   int64  `json:"created"`
}
type Gift struct {
	Code   string `json:"code"`
	Amount int64  `json:"amount"`
	Until  int64  `json:"until"`
}
type Code struct {
	Code string `json:"code"`
}
type Movement struct {
	Key         string `json:"key"`
	Amount      int64  `json:"amount"`
	Method      string `json:"method,omitempty"`
	Destination string `json:"destination,omitempty"`
}
type Withdrawal struct {
	ID      string `json:"id"`
	Amount  int64  `json:"amount"`
	Method  string `json:"method"`
	State   string `json:"state"`
	Created int64  `json:"created"`
}
type Decision struct {
	Reason  string `json:"reason,omitempty"`
	Amount  int64  `json:"amount"`
	Approve bool   `json:"approve"`
}
type PeriodChange struct {
	Period int64  `json:"period"`
	Key    string `json:"key"`
}
type Signup struct {
	Code     string `json:"code,omitempty"`
	Email    string `json:"email"`
	Password string `json:"password"`
	Invite   string `json:"invite,omitempty"`
}
