package api

// Coupon IDs are assigned after confirming the exact recipient set.
type CouponBatch struct {
	TemplateID int64    `json:"template_id,omitempty"`
	Revision   int64    `json:"revision,omitempty"`
	Key        string   `json:"key"`
	Scope      string   `json:"scope"`
	Emails     []string `json:"emails,omitempty"`
	Plan       string   `json:"plan,omitempty"`
	State      string   `json:"state,omitempty"`
	Buyers     string   `json:"buyers,omitempty"`
	Offer      Coupon   `json:"offer"`
}
type BatchReview struct {
	Count     int    `json:"count"`
	Requested int    `json:"requested"`
	Digest    string `json:"digest"`
	Expires   int64  `json:"expires"`
}
type BatchApproval struct {
	Batch  CouponBatch `json:"batch"`
	Review BatchReview `json:"review"`
}
type BatchReceipt struct {
	Key      string  `json:"key"`
	Title    string  `json:"title"`
	Count    int     `json:"count"`
	Created  int64   `json:"created"`
	Redeemed int     `json:"redeemed"`
	Author   string  `json:"author"`
	Scope    string  `json:"scope"`
	Offer    *Coupon `json:"offer,omitempty"`
}

// Refund is a confirmed external event. It is never an instruction to send money.
type Refund struct {
	Order     string `json:"order"`
	Reference string `json:"reference"`
	Payment   string `json:"payment"`
	Amount    int64  `json:"amount"`
	Currency  string `json:"currency"`
	Timestamp int64  `json:"timestamp"`
}
type RefundReview struct {
	Total      int64  `json:"total"`
	ReviewNote string `json:"review_note,omitempty"`
	Reference  string `json:"reference"`
	Order      string `json:"order"`
	Action     string `json:"action"`
	Amount     int64  `json:"amount"`
	Created    int64  `json:"created"`
	State      string `json:"state"`
	Number     string `json:"order_no,omitempty"`
	AppliedTo  string `json:"applied_to,omitempty"`
}
type RefundDecision struct {
	Disposition string `json:"disposition"`
	Reason      string `json:"reason"`
}
type CashRow struct {
	Kind      string `json:"kind"`
	Reference string `json:"reference"`
	Order     string `json:"order"`
	Amount    int64  `json:"amount"`
}
type CashStatement struct {
	Channel  string    `json:"channel,omitempty"`
	From     int64     `json:"from"`
	Until    int64     `json:"until"`
	Currency string    `json:"currency"`
	Entries  []CashRow `json:"entries"`
}
type Variance struct {
	Kind      string `json:"kind"`
	Reference string `json:"reference"`
	Order     string `json:"order"`
	Reason    string `json:"reason"`
	Recorded  int64  `json:"recorded"`
	Reported  int64  `json:"reported"`
}
type Reconciliation struct {
	Manual         int64      `json:"manual"`
	Payments       int64      `json:"payments"`
	Refunds        int64      `json:"refunds"`
	Reported       int64      `json:"reported"`
	Matched        int        `json:"matched"`
	Differences    int        `json:"differences"`
	Items          []Variance `json:"items"`
	LedgerErrors   int        `json:"ledger_errors"`
	PendingReviews int        `json:"pending_reviews"`
}
