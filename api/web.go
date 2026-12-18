package api

type WebOverview struct {
	Account    Account        `json:"account"`
	Wallet     Wallet         `json:"wallet"`
	Store      []CatalogItem  `json:"store"`
	Coupons    []WalletCoupon `json:"coupons"`
	Devices    []Device       `json:"devices"`
	CanAdvance bool           `json:"can_advance"`
}
type AccountLookup struct {
	Account
	Registered int   `json:"registered"`
	Balance    int64 `json:"balance"`
	Commission int64 `json:"commission"`
	MemberBP   int64 `json:"member_bp"`
	ReferralBP int64 `json:"referral_bp"`
	AllOrders  bool  `json:"all_orders"`
}
