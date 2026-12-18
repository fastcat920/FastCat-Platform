package api

// FrontPool is versioned. Publishing a route pins its members and strategy
// until the operator approves a replacement generation.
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
