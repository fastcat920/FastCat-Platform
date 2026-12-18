package api

// ResourceSpec is descriptive inventory, never a credential or a shell command.
// Costs use the same CNY cents as orders. Expires, when set, is a Unix timestamp.
type ResourceSpec struct {
	Provider string `json:"provider"`
	Account  string `json:"account"`
	Kind     string `json:"kind"`
	Region   string `json:"region"`
	Name     string `json:"name"`
	Value    string `json:"value"`
	External string `json:"external"`
	Monthly  int64  `json:"monthly"`
	Expires  int64  `json:"expires"`
}
type ResourceRequest struct {
	Key  string       `json:"key"`
	Spec ResourceSpec `json:"spec"`
}
type ResourceJob struct {
	ID       string       `json:"id"`
	Spec     ResourceSpec `json:"spec"`
	State    string       `json:"state"`
	Seal     string       `json:"seal"`
	Deadline int64        `json:"deadline"`
	External string       `json:"external"`
	Agent    string       `json:"agent"`
	Attempts int          `json:"attempts"`
	Reason   string       `json:"reason"`
	Revision int64        `json:"revision"`
	Updated  int64        `json:"updated"`
}
type Confirmation struct {
	ID      string `json:"id"`
	Seal    string `json:"seal"`
	Monthly int64  `json:"monthly"`
}
type ResourceLink struct {
	ID       string `json:"id"`
	Agent    string `json:"agent"`
	Revision int64  `json:"revision"`
}
type CloudOffer struct {
	Account string `json:"account"`
	Region  string `json:"region"`
	Kind    string `json:"kind"`
	Monthly int64  `json:"monthly"`
}
type CloudOverview struct {
	Offers     []CloudOffer    `json:"offers,omitempty"`
	Simulation bool            `json:"simulation"`
	Budget     int64           `json:"budget"`
	Monthly    int64           `json:"monthly"`
	Pending    int64           `json:"pending"`
	Items      []ResourceJob   `json:"items"`
	Alerts     []Alert         `json:"alerts"`
	Events     []ResourceEvent `json:"events"`
	Notices    int             `json:"notices"`
	Backlog    []Notice        `json:"backlog"`
	Failed     int             `json:"failed"`
}
type Alert struct {
	ID           string `json:"id"`
	Kind         string `json:"kind"`
	Object       string `json:"object"`
	Level        string `json:"level"`
	Opened       int64  `json:"opened"`
	Acknowledged int64  `json:"acknowledged"`
}
type ResourceEvent struct {
	Job    string `json:"job"`
	State  string `json:"state"`
	At     int64  `json:"at"`
	Reason string `json:"reason"`
}
type Notice struct {
	ID       string `json:"id"`
	Topic    string `json:"topic"`
	Ref      string `json:"ref"`
	Audience string `json:"audience"`
	Created  int64  `json:"created"`
}
