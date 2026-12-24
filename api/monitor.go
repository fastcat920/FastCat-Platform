package api

// Peer is a provisioned service identity, never an address supplied by a browser.
type LinkSample struct {
	Peer  string `json:"peer"`
	State string `json:"state"`
	MS    int64  `json:"ms"`
}

// EntrySessions counts authenticated client QUIC connections, not UDP
// mappings. An empty ID denotes a connection without an entrance label.
type EntrySessions struct {
	Line   string `json:"line,omitempty"`
	ID     string `json:"id"`
	Active int64  `json:"active"`
	RTT    int64  `json:"rtt_ms"`
}
type EntryTraffic struct {
	Line    string `json:"line"`
	Machine string `json:"machine"`
	Up      int64  `json:"up"`
	Down    int64  `json:"down"`
}
type ServiceStats struct {
	SharedLanding bool `json:"shared_landing,omitempty"`
	// A non-nil empty list is an observed zero. Old Agents omit the field.
	Sessions    *[]EntrySessions `json:"sessions,omitempty"`
	Diagnostics int              `json:"diagnostics,omitempty"`
	Links       []LinkSample     `json:"links,omitempty"`
	ProbeMS     int64            `json:"probe_ms"`
	Active      int64            `json:"active"`
	Dropped     uint64           `json:"dropped"`
	Failed      uint64           `json:"failed"`
}
type MachineSample struct {
	At   int64 `json:"at"`
	CPU  int   `json:"cpu"`
	RAM  int   `json:"ram"`
	Disk int   `json:"disk"`
	Rx   int64 `json:"rx"`
	Tx   int64 `json:"tx"`
	TCP  int64 `json:"tcp"`
}
type RouteLink struct {
	From  string `json:"from"`
	To    string `json:"to"`
	Seen  int64  `json:"seen"`
	MS    int64  `json:"ms"`
	State string `json:"state"`
}

type RouteCheck struct {
	Kind   string `json:"kind"`
	State  string `json:"state"`
	MS     int64  `json:"ms,omitempty"`
	Up     int64  `json:"up,omitempty"`
	Down   int64  `json:"down,omitempty"`
	Status int    `json:"status,omitempty"`
	Target string `json:"target,omitempty"`
	Via    string `json:"via,omitempty"`
}
type EntranceProbe struct {
	Checks []RouteCheck `json:"checks,omitempty"`
	ID     string       `json:"id"`
	MS     int64        `json:"ms"`
	State  string       `json:"state"`
}
type RouteReport struct {
	Standby   bool            `json:"standby,omitempty"`
	Domain    *EntranceProbe  `json:"domain,omitempty"`
	Job       string          `json:"job"`
	At        int64           `json:"at"`
	Available bool            `json:"available"`
	Entrances []EntranceProbe `json:"entrances"`
	Hops      []HopHealth     `json:"hops"`
	Links     []RouteLink     `json:"links,omitempty"`
}
