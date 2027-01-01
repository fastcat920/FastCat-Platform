package api

type PlanSummary struct {
	Days   int64 `json:"days"`
	Active bool  `json:"active"`
	Renew  bool  `json:"renew"`
	Soon   bool  `json:"soon"`
	Reset  bool  `json:"reset"`
}
type WebOverview struct {
	Marketing      MarketingInbox `json:"marketing"`
	Summary        PlanSummary    `json:"summary"`
	InviteURL      string         `json:"invite_url,omitempty"`
	Account        Account        `json:"account"`
	Wallet         Wallet         `json:"wallet"`
	Store          []CatalogItem  `json:"store"`
	Coupons        []WalletCoupon `json:"coupons"`
	RemovedDevices []Device       `json:"removed_devices,omitempty"`
	Devices        []Device       `json:"devices"`
	CanAdvance     bool           `json:"can_advance"`
}
type AccountLookup struct {
	UseDefault bool `json:"use_default,omitempty"`
	Account
	Registered int   `json:"registered"`
	Balance    int64 `json:"balance"`
	Commission int64 `json:"commission"`
	MemberBP   int64 `json:"member_bp"`
	ReferralBP int64 `json:"referral_bp"`
	AllOrders  bool  `json:"all_orders"`
}
