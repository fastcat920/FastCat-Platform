package api

import (
	"encoding/json"
	"strconv"
)

type Deployment struct {
	// Capabilities are scoped to the latest HTTP exchange, never persisted or signed.
	DevicePresence bool            `json:"-"`
	Agent          string          `json:"agent"`
	Revision       int64           `json:"revision"`
	Spec           json.RawMessage `json:"spec"`
}

// ConfigVersion scopes monotonic deployment revisions to one service.
func (d Deployment) ConfigVersion() string { return d.Agent + "-" + strconv.FormatInt(d.Revision, 10) }

type Observation struct {
	Stats   *ServiceStats `json:"stats,omitempty"`
	Desired int64         `json:"desired"`
	Applied int64         `json:"applied"`
	Healthy bool          `json:"healthy"`
	Reason  string        `json:"reason"`
}

// AgentReport contains a private snapshot, separate from the fleet's public
// health record. Omission indicates a legacy reporter, [] means measured zero.
type AgentReport struct {
	Observation
	ActiveGrants *[]string `json:"active_grants,omitempty"`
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
	Icon        string   `json:"icon,omitempty"`
	Description string   `json:"description,omitempty"`
	ManualOnly  bool     `json:"manual_only,omitempty"`
	Primary     []string `json:"primary,omitempty"`
	Name        string   `json:"name,omitempty"`
	ID          string   `json:"id"`
	Lines       []string `json:"lines"`
}

// SelectableGroups omits the implicit one-line groups written by older
// deployments. An explicit group may have only one entitled member left.
// Do not mutate shared snapshots or infer membership from a name prefix.
func (n Network) SelectableGroups() []Group {
	var groups []Group
	for _, g := range n.Groups {
		if len(g.Lines) == 1 && g.ID == g.Lines[0] {
			continue
		}
		groups = append(groups, g)
	}
	return groups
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
