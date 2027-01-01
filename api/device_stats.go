package api

// DeviceStatsFilter uses the same grouping key for the table and its drill-down.
// Page starts at one. Value is empty for a summary.
type DeviceStatsFilter struct {
	Group    string `json:"group"`
	Value    string `json:"value,omitempty"`
	Platform string `json:"platform,omitempty"`
	State    string `json:"state,omitempty"`
	VPNState string `json:"vpn_state,omitempty"`
	Query    string `json:"query,omitempty"`
	Page     int    `json:"page"`
}
type DeviceDistribution struct {
	Key           string `json:"key"`
	Platform      string `json:"platform"`
	Version       string `json:"version"`
	Build         int64  `json:"build"`
	Devices       int64  `json:"devices"`
	Users         int64  `json:"users"`
	ActiveUsers   int64  `json:"active_users"`
	OnlineUsers   int64  `json:"online_users"`
	OnlineDevices int64  `json:"online_devices"`
	VPNUsers      int64  `json:"vpn_users"`
	VPNDevices    int64  `json:"vpn_devices"`
}
type DeviceStatsRow struct {
	Ref          string `json:"ref"`
	Member       int64  `json:"member_no"`
	Email        string `json:"email"`
	Name         string `json:"name"`
	Platform     string `json:"platform"`
	OS           string `json:"os_version"`
	Version      string `json:"version"`
	Build        int64  `json:"build"`
	Location     string `json:"location"`
	ISP          string `json:"isp"`
	LocatedAt    int64  `json:"located_at"`
	SessionState string `json:"session_state"`
	VPNState     string `json:"vpn_state"`
	LastSeen     int64  `json:"last_seen"`
	State        string `json:"state"`
	RemovedAt    int64  `json:"removed_at"`
	LastOnline   int64  `json:"last_online"`
}
type DeviceStats struct {
	At            int64                `json:"at"`
	Database      string               `json:"database"`
	Users         int64                `json:"users"`
	Devices       int64                `json:"devices"`
	SignedIn      int64                `json:"signed_in"`
	ActiveUsers   int64                `json:"active_users"`
	OnlineUsers   int64                `json:"online_users"`
	OnlineDevices int64                `json:"online_devices"`
	VPNUsers      int64                `json:"vpn_users"`
	VPNDevices    int64                `json:"vpn_devices"`
	Unknown       int64                `json:"unknown"`
	Located       int64                `json:"located"`
	Groups        []DeviceDistribution `json:"groups"`
	Rows          []DeviceStatsRow     `json:"rows"`
	Total         int64                `json:"total"`
}

// Periods use inclusive Beijing calendar dates. For a one-day period each
// point represents an hour. Peaks are minute samples, not sums of users.
type DeviceTrendQuery struct {
	Period   string `json:"period"`
	Platform string `json:"platform,omitempty"`
	From     string `json:"from,omitempty"`
	Until    string `json:"until,omitempty"`
}
type DeviceTrendPoint struct {
	At                int64 `json:"at"`
	ActiveUsers       int64 `json:"active_users"`
	ActiveDevices     int64 `json:"active_devices"`
	OnlinePeakUsers   int64 `json:"online_peak_users"`
	OnlinePeakDevices int64 `json:"online_peak_devices"`
	OnlineSamples     int64 `json:"online_samples"`
	// PeakUsers / PeakDevices are confirmed VPN connections, including legacy samples.
	PeakUsers   int64 `json:"peak_users"`
	PeakDevices int64 `json:"peak_devices"`
	Samples     int64 `json:"samples"`
	Incomplete  int64 `json:"incomplete"`
}
type DeviceTrends struct {
	Hourly bool               `json:"hourly"`
	Points []DeviceTrendPoint `json:"points"`
	Total  DeviceTrendPoint   `json:"total"`
}
