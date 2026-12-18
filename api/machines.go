package api

// Machine registration is separate from the per-service identity and revision.
type MachineInput struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Address string `json:"address"`
	Region  string `json:"region"`
	Note    string `json:"note"`
}
type Machine struct {
	MachineInput
	Enabled      bool             `json:"enabled"`
	Version      int64            `json:"version"`
	Seen         int64            `json:"seen"`
	Online       bool             `json:"online"`
	Legacy       bool             `json:"legacy"`
	PendingUntil int64            `json:"pending_until"`
	Info         MachineInfo      `json:"info"`
	Services     []MachineService `json:"services"`
}
type MachineService struct {
	Seen      int64         `json:"seen"`
	Stats     *ServiceStats `json:"stats,omitempty"`
	ID        string        `json:"id"`
	Role      string        `json:"role"`
	Port      int           `json:"port"`
	Transport string        `json:"transport"`
	Enabled   bool          `json:"enabled"`
	Healthy   bool          `json:"healthy"`
	Reason    string        `json:"reason"`
	Desired   int64         `json:"desired"`
	Applied   int64         `json:"applied"`
	Lines     []string      `json:"lines"`
}
type MachineInfo struct {
	Receipt     *AgentReceipt `json:"maintenance,omitempty"`
	OS          string        `json:"os"`
	Arch        string        `json:"arch"`
	Build       string        `json:"build"`
	CPU         int           `json:"cpu"`
	RAM         int           `json:"ram"`
	Disk        int           `json:"disk"`
	Rx          int64         `json:"rx"`
	Tx          int64         `json:"tx"`
	Connections int64         `json:"connections"`
	Ports       []string      `json:"ports"`
}
type MachineLease struct {
	Command  *AgentCommand `json:"command,omitempty"`
	Enabled  bool          `json:"enabled"`
	Services []ServiceSlot `json:"services"`
}
type ServiceSlot struct {
	ID        string `json:"id"`
	Role      string `json:"role"`
	Port      int    `json:"port"`
	Transport string `json:"transport"`
}
type MachineChange struct {
	MachineInput
	Version int64 `json:"version"`
	Enabled bool  `json:"enabled"`
}
type MachineTicket struct {
	Invitation
	ID string `json:"id"`
}
type MachineArchive struct {
	Version int64  `json:"version"`
	Address string `json:"address"`
}
type MachineOnboarding struct {
	State   string `json:"state"`
	Expires int64  `json:"expires"`
}
type ServiceClaim struct {
	ID  string `json:"id"`
	CSR []byte `json:"csr"`
}
