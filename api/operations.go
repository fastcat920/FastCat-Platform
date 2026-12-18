package api

import "encoding/json"

type Deployment struct {
	Agent    string          `json:"agent"`
	Revision int64           `json:"revision"`
	Spec     json.RawMessage `json:"spec"`
}
type Observation struct {
	Stats   *ServiceStats `json:"stats,omitempty"`
	Desired int64         `json:"desired"`
	Applied int64         `json:"applied"`
	Healthy bool          `json:"healthy"`
	Reason  string        `json:"reason"`
}
type FleetMember struct {
	Role string `json:"role"`
	ID   string `json:"id"`
	Observation
	Fresh bool  `json:"fresh"`
	Seen  int64 `json:"seen"`
}
type Path struct {
	Revision int64    `json:"revision,omitempty"`
	Targets  []int64  `json:"targets,omitempty"`
	Line     string   `json:"line"`
	Agents   []string `json:"agents"`
	Group    string   `json:"group"`
}
type Group struct {
	ID    string   `json:"id"`
	Lines []string `json:"lines"`
}

type HopHealth struct {
	Agent   string `json:"agent"`
	Role    string `json:"role"`
	Desired int64  `json:"desired"`
	Applied int64  `json:"applied"`
	Pinned  int64  `json:"pinned"`
	Seen    int64  `json:"seen"`
	State   string `json:"state"`
}
type PathHealth struct {
	Line      string      `json:"line"`
	Group     string      `json:"group"`
	Available bool        `json:"available"`
	Hops      []HopHealth `json:"hops"`
}
