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
	Plan        string  `json:"plan"`
	Visible     bool    `json:"visible"`
	Renewable   bool    `json:"renewable"`
	Advance     bool    `json:"advance"`
	Description string  `json:"description"`
	Prices      []Price `json:"prices"`
}
type CatalogItem struct {
	Product
	Name    string `json:"name"`
	Devices int    `json:"devices"`
	Quota   int64  `json:"quota"`
}
type Benefits struct {
	Email      string `json:"email"`
	MemberBP   int64  `json:"member_bp"`
	ReferralBP int64  `json:"referral_bp"`
	AllOrders  bool   `json:"all_orders"`
}
type Coupon struct {
	ID        string   `json:"id"`
	Title     string   `json:"title"`
	Plan      string   `json:"plan,omitempty"`
	Periods   []int    `json:"periods,omitempty"`
	Minimum   int64    `json:"minimum"`
	FirstOnly bool     `json:"first_only"`
	Stackable bool     `json:"stackable"`
	Discount  Discount `json:"discount"`
	From      int64    `json:"from"`
	Until     int64    `json:"until"`
}
type Award struct {
	Email  string `json:"email"`
	Coupon Coupon `json:"coupon"`
}
type WalletCoupon struct {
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
type Quote struct {
	Action     string `json:"action"`
	Plan       string `json:"plan"`
	Months     int    `json:"months"`
	Original   int64  `json:"original"`
	Campaign   string `json:"campaign,omitempty"`
	Activity   int64  `json:"activity"`
	CouponID   string `json:"coupon_id,omitempty"`
	Coupon     int64  `json:"coupon"`
	Member     int64  `json:"member"`
	Final      int64  `json:"final"`
	Balance    int64  `json:"balance"`
	Payable    int64  `json:"payable"`
	Monthly    int64  `json:"monthly"`
	DiscountBP int64  `json:"discount_bp"`
	Version    string `json:"version"`
	ValidUntil int64  `json:"valid_until"`
}
type Checkout struct {
	Cart     Cart   `json:"cart"`
	Expected string `json:"expected"`
	Expires  int64  `json:"expires"`
	Key      string `json:"key"`
}
type Order struct {
	Refunded    int64  `json:"refunded,omitempty"`
	CheckoutURL string `json:"checkout_url,omitempty"`
	ID          string `json:"id"`
	State       string `json:"state"`
	Quote       Quote  `json:"quote"`
	Created     int64  `json:"created"`
	Expires     int64  `json:"expires"`
	Paid        int64  `json:"paid,omitempty"`
}
type Payment struct {
	Reference string `json:"reference"`
	Order     string `json:"order"`
	Amount    int64  `json:"amount"`
	Currency  string `json:"currency"`
	Timestamp int64  `json:"timestamp"`
}
type Wallet struct {
	Balance    int64  `json:"balance"`
	Commission int64  `json:"commission"`
	Code       string `json:"invite_code"`
	Invited    int64  `json:"invited"`
	Valid      int64  `json:"valid"`
	MemberBP   int64  `json:"member_bp"`
	ReferralBP int64  `json:"referral_bp"`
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
	Approve bool `json:"approve"`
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
