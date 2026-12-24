package api

type MaintenanceInput struct {
	Key      string   `json:"key"`
	Action   string   `json:"action"`
	Machines []string `json:"machines"`
}
type MaintenanceTarget struct {
	Address  string   `json:"address,omitempty"`
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Version  int64    `json:"version"`
	From     string   `json:"from"`
	To       string   `json:"to"`
	SHA      string   `json:"sha256,omitempty"`
	Lines    []string `json:"lines"`
	Services []string `json:"services"`
}
type MaintenancePlan struct {
	Input   MaintenanceInput    `json:"input"`
	Targets []MaintenanceTarget `json:"targets"`
	Digest  string              `json:"digest"`
}
type MaintenanceApproval struct {
	Input  MaintenanceInput `json:"input"`
	Digest string           `json:"digest"`
}
type MaintenanceRecord struct {
	ID       string            `json:"id"`
	Batch    string            `json:"batch"`
	Action   string            `json:"action"`
	State    string            `json:"state"`
	Reason   string            `json:"reason"`
	Created  int64             `json:"created"`
	Started  int64             `json:"started"`
	Finished int64             `json:"finished"`
	Target   MaintenanceTarget `json:"target"`
}
type CommandPin struct {
	Host string `json:"host"`
	Key  []byte `json:"key"`
}
type AgentCommand struct {
	ID        string `json:"id"`
	Host      string `json:"host"`
	Seq       int64  `json:"seq"`
	Action    string `json:"action"`
	From      string `json:"from"`
	To        string `json:"to"`
	SHA       string `json:"sha256,omitempty"`
	Issued    int64  `json:"issued"`
	Expires   int64  `json:"expires"`
	Signature []byte `json:"signature,omitempty"`
}
type AgentReceipt struct {
	ID       string `json:"id"`
	Seq      int64  `json:"seq"`
	State    string `json:"state"`
	Reason   string `json:"reason"`
	Current  string `json:"current"`
	Previous string `json:"previous"`
	Highest  int64  `json:"highest"`
}
