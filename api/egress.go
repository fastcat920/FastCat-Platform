package api

type BoardRoute struct {
	Action      string   `json:"action"`
	Match       []string `json:"match"`
	Value       string   `json:"action_value"`
	Unsupported string   `json:"unsupported,omitempty"`
}
type EgressPolicy struct {
	Number  int64        `json:"number,omitempty"`
	Board   *BoardRoute  `json:"board,omitempty"`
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
	// A creation template expands into independent lines once. It is not a
	// live reference to the group of destination machines.
	Template *RouteInput `json:"template,omitempty"`
	Exits    []string    `json:"exits,omitempty"`
	Key      string      `json:"key"`
	Lines    []RouteRef  `json:"lines"`
	Kind     string      `json:"kind"`
	Target   string      `json:"target"`
}
type BatchRoutesPlan struct {
	SourceVersion int64       `json:"source_version,omitempty"`
	Input         BatchRoutes `json:"input"`
	Plans         []RoutePlan `json:"plans"`
	Digest        string      `json:"digest"`
}
type BatchRoutesApproval struct {
	Input  BatchRoutes `json:"input"`
	Digest string      `json:"digest"`
}
