package api

type EgressPolicy struct {
	ID      string       `json:"id"`
	Name    string       `json:"name"`
	Version int64        `json:"version"`
	Default string       `json:"default"`
	DNS     string       `json:"dns,omitempty"`
	Rules   []EgressRule `json:"rules"`
}
type EgressRule struct {
	Priority int    `json:"priority"`
	Domain   string `json:"domain,omitempty"`
	Prefix   string `json:"prefix,omitempty"`
	Network  string `json:"network,omitempty"`
	From     uint16 `json:"from,omitempty"`
	To       uint16 `json:"to,omitempty"`
	Action   string `json:"action"`
}
type RouteRef struct {
	ID       string `json:"id"`
	Revision int64  `json:"revision"`
}
type BatchRoutes struct {
	Key    string     `json:"key"`
	Lines  []RouteRef `json:"lines"`
	Kind   string     `json:"kind"`
	Target string     `json:"target"`
}
type BatchRoutesPlan struct {
	Input  BatchRoutes `json:"input"`
	Plans  []RoutePlan `json:"plans"`
	Digest string      `json:"digest"`
}
type BatchRoutesApproval struct {
	Input  BatchRoutes `json:"input"`
	Digest string      `json:"digest"`
}
