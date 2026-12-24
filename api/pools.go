package api

// Each published route pins one version. An opted-in pool edit stages a
// replacement without changing the currently published members.
type FrontPool struct {
	ID       string        `json:"id"`
	Name     string        `json:"name"`
	Version  int64         `json:"version"`
	Strategy string        `json:"strategy"`
	Members  []FrontMember `json:"members"`
}
type FrontMember struct {
	Machine string `json:"machine"`
	Weight  int    `json:"weight"`
}
type TemplateDelete struct {
	Version int64 `json:"version"`
}
type Entrances struct {
	Race     bool     `json:"race"`
	Fallback []string `json:"fallback"`
}

type PoolSync struct {
	Pool    string `json:"pool"`
	Line    string `json:"line"`
	Name    string `json:"name"`
	Version int64  `json:"version"`
	State   string `json:"state"`
	Reason  string `json:"reason"`
}

// LineGroup is an administrative draft. Only a filtered publication reaches devices.
type LineGroup struct {
	ClientName string            `json:"client_name,omitempty"`
	Position   int               `json:"position,omitempty"`
	Published  *GroupPublication `json:"published,omitempty"`
	ID         string            `json:"id"`
	Name       string            `json:"name"`
	Version    int64             `json:"version"`
	Lines      []string          `json:"lines"`
}

type GroupPublication struct {
	Version  int64    `json:"version"`
	Name     string   `json:"name"`
	Position int      `json:"position"`
	Lines    []string `json:"lines"`
	Time     int64    `json:"time"`
}
type GroupReview struct {
	Version  int64  `json:"version"`
	Withdraw bool   `json:"withdraw"`
	Token    string `json:"token,omitempty"`
}
type GroupImpact struct {
	Plan   string   `json:"plan"`
	Name   string   `json:"name"`
	Before []string `json:"before"`
	After  []string `json:"after"`
}
type GroupPreview struct {
	Group    LineGroup     `json:"group"`
	Withdraw bool          `json:"withdraw"`
	Plans    []GroupImpact `json:"plans"`
	Token    string        `json:"token"`
}
