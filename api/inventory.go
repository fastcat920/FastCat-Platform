package api

// CloudAccount is a local directory entry. Broker permissions come only from
// the server's pricing catalog. These objects never contain credentials.
type CloudAccount struct {
	Alias   string `json:"alias"`
	Vendor  string `json:"vendor"`
	Label   string `json:"label"`
	Version int64  `json:"version"`
	Updated int64  `json:"updated"`
}

// A missing fee means unknown. An explicit zero is a known free service.
type HostExpense struct {
	Machine  string `json:"machine"`
	Version  int64  `json:"version"`
	Currency string `json:"currency"`
	Monthly  *int64 `json:"monthly,omitempty"`
	Expires  int64  `json:"expires"`
	Updated  int64  `json:"updated"`
}
type Inventory struct {
	Accounts    []CloudAccount  `json:"accounts"`
	Expenses    []HostExpense   `json:"expenses"`
	Mirrors     []MirrorReceipt `json:"mirrors"`
	Publication int64           `json:"publication"`
}
type MirrorReceipt struct {
	Resource string `json:"resource"`
	Account  string `json:"account"`
	Bucket   string `json:"bucket"`
	Revision int64  `json:"revision"`
	Object   string `json:"object"`
	State    string `json:"state"`
	Updated  int64  `json:"updated"`
}
type InventoryChange struct {
	ID       string `json:"id"`
	Revision int64  `json:"revision"`
	Value    string `json:"value"`
	Expires  int64  `json:"expires"`
	Token    string `json:"token,omitempty"`
}
type InventoryPreview struct {
	Current  ResourceSpec `json:"current"`
	Proposed ResourceSpec `json:"proposed"`
	Affected []string     `json:"affected"`
	Token    string       `json:"token"`
}
type CostItem struct {
	Item     string `json:"item"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Account  string `json:"account"`
	Machine  string `json:"machine"`
	Region   string `json:"region"`
	Currency string `json:"currency"`
	Amount   *int64 `json:"amount,omitempty"`
	Source   string `json:"source"`
	Expires  int64  `json:"expires"`
}
type CostPeriod struct {
	Period string     `json:"period"`
	AsOf   int64      `json:"as_of"`
	Items  []CostItem `json:"items"`
}
