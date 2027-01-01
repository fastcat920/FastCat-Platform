package api

// These benefits never create priced order periods or cash.
type Bonus struct {
	Days   int   `json:"days,omitempty"`
	Months int   `json:"months,omitempty"`
	Bytes  int64 `json:"bytes,omitempty"`
}

func (b Bonus) Empty() bool { return b == (Bonus{}) }
func (b Bonus) Valid() bool {
	return b.Days >= 0 && b.Days <= 3650 && b.Months >= 0 && b.Months <= 60 && b.Bytes >= 0 && b.Bytes <= 100000<<30
}

type OfferScope struct {
	Plans       []string `json:"plans,omitempty"`
	Periods     []int    `json:"periods,omitempty"`
	Kinds       []string `json:"kinds,omitempty"`
	Audience    string   `json:"audience,omitempty"`
	LapsedDays  int      `json:"lapsed_days,omitempty"`
	Minimum     int64    `json:"minimum,omitempty"`
	UpgradeOnly bool     `json:"upgrade_only,omitempty"`
}
type Promotion struct {
	Summary  string `json:"summary,omitempty"`
	ShowHome bool   `json:"show_home,omitempty"`
	Notify   bool   `json:"notify,omitempty"`
	ID       int64  `json:"id"`
	Revision int64  `json:"revision"`
	Campaign
	Scope    OfferScope `json:"scope"`
	Priority int        `json:"priority"`
	PerUser  int        `json:"per_user"`
	Bonus    Bonus      `json:"bonus"`
	Enabled  bool       `json:"enabled"`
}
type QuotePreview struct {
	Email string `json:"email"`
	Cart  Cart   `json:"cart"`
}

type CouponTemplate struct {
	ID         int64  `json:"id"`
	Revision   int64  `json:"revision"`
	Offer      Coupon `json:"offer"`
	Trigger    string `json:"trigger"`
	OffsetDays int    `json:"offset_days"`
	Days       int    `json:"days"`
	Code       string `json:"code,omitempty"`
	Limit      int    `json:"limit"`
	PerUser    int    `json:"per_user"`
	Enabled    bool   `json:"enabled"`
}
type CouponTemplateRow struct {
	CouponTemplate
	Issued    int `json:"issued"`
	Used      int `json:"used"`
	Voided    int `json:"voided"`
	Revocable int `json:"revocable"`
}
type TemplateRef struct {
	ID       int64 `json:"id"`
	Revision int64 `json:"revision"`
}

type PromotionRow struct {
	Promotion
	Paid         int   `json:"paid"`
	Pending      int   `json:"pending"`
	Participants int   `json:"participants"`
	Net          int64 `json:"net"`
	Discounted   int64 `json:"discounted"`
}

type GiftOffer struct {
	Kind    string `json:"kind"`
	Amount  int64  `json:"amount,omitempty"`
	Plan    string `json:"plan,omitempty"`
	Benefit Bonus  `json:"benefit"`
}
type GiftBatch struct {
	ID        int64     `json:"id"`
	Revision  int64     `json:"revision"`
	Name      string    `json:"name"`
	Prefix    string    `json:"prefix"`
	Offer     GiftOffer `json:"offer"`
	Until     int64     `json:"until"`
	Enabled   bool      `json:"enabled"`
	Voided    bool      `json:"voided"`
	Total     int       `json:"total"`
	Redeemed  int       `json:"redeemed"`
	Waiting   int       `json:"waiting"`
	Revoked   int       `json:"revoked"`
	Created   int64     `json:"created"`
	Author    string    `json:"author"`
	CanExport bool      `json:"can_export"`
}
type GiftBatchWrite struct {
	Key      string    `json:"key"`
	Action   string    `json:"action"`
	ID       int64     `json:"id,omitempty"`
	Revision int64     `json:"revision,omitempty"`
	Card     int64     `json:"card,omitempty"`
	Name     string    `json:"name,omitempty"`
	Prefix   string    `json:"prefix,omitempty"`
	Offer    GiftOffer `json:"offer,omitempty"`
	Until    int64     `json:"until,omitempty"`
	Count    int       `json:"count,omitempty"`
}
type GiftExport struct {
	ID       int64 `json:"id"`
	Revision int64 `json:"revision"`
	Confirm  bool  `json:"confirm"`
}
type GiftPreview struct {
	Name       string    `json:"name"`
	Suffix     string    `json:"suffix"`
	PlanName   string    `json:"plan_name,omitempty"`
	PlanNameEN string    `json:"plan_name_en,omitempty"`
	Offer      GiftOffer `json:"offer"`
	Mode       string    `json:"mode"`
	Previous   int64     `json:"previous"`
	Until      int64     `json:"until"`
	Version    string    `json:"version"`
	Expires    int64     `json:"expires"`
}
type GiftRedeem struct {
	Code     string `json:"code"`
	Expected string `json:"expected,omitempty"`
	Expires  int64  `json:"expires,omitempty"`
	Defer    bool   `json:"defer,omitempty"`
}
type GiftCardRecord struct {
	ID        int64     `json:"id"`
	Suffix    string    `json:"suffix"`
	Email     string    `json:"email,omitempty"`
	State     string    `json:"state"`
	Redeemed  int64     `json:"redeemed"`
	Activated int64     `json:"activated"`
	Scheduled int64     `json:"scheduled"`
	Name      string    `json:"name"`
	Offer     GiftOffer `json:"offer"`
}

type ReferralOptions struct {
	Kinds         []string `json:"kinds,omitempty"`
	DelayDays     int      `json:"delay_days,omitempty"`
	Minimum       int64    `json:"minimum,omitempty"`
	MinWithdrawal int64    `json:"min_withdrawal,omitempty"`
	MonthlyCap    int64    `json:"monthly_cap,omitempty"`
	MaxOrders     int      `json:"max_orders,omitempty"`
	Months        int      `json:"months,omitempty"`
	NoTransfer    bool     `json:"no_transfer,omitempty"`
	NoWithdrawal  bool     `json:"no_withdrawal,omitempty"`
	Inviter       Bonus    `json:"inviter"`
	Invitee       Bonus    `json:"invitee"`
	CouponID      int64    `json:"coupon_id,omitempty"`
}
type ReferralPolicy struct {
	Revision int64            `json:"revision"`
	BP       int64            `json:"bp"`
	All      bool             `json:"all_orders"`
	Options  *ReferralOptions `json:"options,omitempty"`
}
type ReferralOverview struct {
	Linked  int64 `json:"linked"`
	Valid   int64 `json:"valid"`
	Pending int64 `json:"pending"`
	Earned  int64 `json:"earned"`
	Debt    int64 `json:"debt"`
}
type InvitationLink struct {
	Email   string `json:"email"`
	Invited string `json:"invited"`
	Created int64  `json:"created"`
	Valid   bool   `json:"valid"`
	Earned  int64  `json:"earned"`
}
type Promoter struct {
	MemberBP   int64  `json:"member_bp"`
	ID         int64  `json:"id"`
	Revision   int64  `json:"revision"`
	Email      string `json:"email"`
	Code       string `json:"code"`
	Disabled   bool   `json:"disabled"`
	Custom     bool   `json:"custom"`
	BP         int64  `json:"bp"`
	All        bool   `json:"all_orders"`
	Invited    int    `json:"invited"`
	Valid      int    `json:"valid"`
	Commission int64  `json:"commission"`
	Debt       int64  `json:"debt"`
	Pending    int64  `json:"pending"`
	Earned     int64  `json:"earned"`
}
type PromoterEdit struct {
	MemberBP *int64 `json:"member_bp,omitempty"`
	ID       int64  `json:"id"`
	Revision int64  `json:"revision"`
	Action   string `json:"action"`
	BP       int64  `json:"bp,omitempty"`
	Custom   bool   `json:"custom,omitempty"`
	All      bool   `json:"all_orders,omitempty"`
}
type RewardRecord struct {
	Order    string `json:"order"`
	Email    string `json:"email"`
	Invited  string `json:"invited"`
	Kind     string `json:"kind"`
	BP       int64  `json:"bp"`
	Base     int64  `json:"base"`
	Original int64  `json:"original"`
	Net      int64  `json:"net"`
	Created  int64  `json:"created"`
	Due      int64  `json:"due"`
	Settled  int64  `json:"settled"`
	State    string `json:"state"`
	Bonus    Bonus  `json:"bonus"`
}

type MarketingMessage struct {
	ID     int64  `json:"id"`
	Title  string `json:"title"`
	Body   string `json:"body"`
	Topic  string `json:"topic"`
	Target string `json:"target"`
	Time   int64  `json:"time"`
	Read   bool   `json:"read"`
}
type MarketingInbox struct {
	Version string             `json:"version"`
	Unread  int                `json:"unread"`
	Items   []MarketingMessage `json:"items"`
}
type MarketingRead struct {
	IDs []int64 `json:"ids"`
}
type CouponOption struct {
	Plan   string `json:"plan"`
	Months int    `json:"months"`
}
