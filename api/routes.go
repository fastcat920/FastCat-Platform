package api

type RouteInput struct {
	Policy   string   `json:"policy,omitempty"`
	Key      string   `json:"key"`
	Line     string   `json:"line"`
	Revision int64    `json:"revision"`
	Name     string   `json:"name"`
	Mode     string   `json:"mode"`
	Pool     string   `json:"pool,omitempty"`
	Relay    string   `json:"relay,omitempty"`
	Front    string   `json:"front"`
	Exit     string   `json:"exit"`
	Port     int      `json:"port"`
	Rate     int64    `json:"rate_bp"`
	Plans    []string `json:"plans"`
}
type RouteNode struct {
	ServiceSlot
	Machine string `json:"machine"`
	Name    string `json:"name"`
	Address string `json:"address"`
	Version int64  `json:"version"`
	Weight  int    `json:"weight,omitempty"`
	Branch  int    `json:"branch"`
}
type RoutePlan struct {
	Policy      *EgressPolicy `json:"policy,omitempty"`
	Strategy    string        `json:"strategy,omitempty"`
	PoolVersion int64         `json:"pool_version,omitempty"`
	PoolName    string        `json:"pool_name,omitempty"`
	Input       RouteInput    `json:"input"`
	Line        string        `json:"line"`
	Nodes       []RouteNode   `json:"nodes"`
	Digest      string        `json:"digest"`
}
type RouteApproval struct {
	Input  RouteInput `json:"input"`
	Digest string     `json:"digest"`
}
type RouteJob struct {
	ID      string    `json:"id"`
	State   string    `json:"state"`
	Reason  string    `json:"reason"`
	Created int64     `json:"created"`
	Plan    RoutePlan `json:"plan"`
}
