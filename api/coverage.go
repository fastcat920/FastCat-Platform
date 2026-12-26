package api

// PlanCoverage does not expose addresses, credentials or the other plans on a line.
type PlanCoverage struct {
	Plan     string     `json:"plan"`
	Revision string     `json:"revision"`
	Lines    []PlanLine `json:"lines"`
}
type PlanLine struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Assigned  bool     `json:"assigned"`
	Sources   []string `json:"sources"`
	Enabled   bool     `json:"enabled"`
	Available bool     `json:"available"`
	Pending   bool     `json:"pending"`
}
type PlanLinesChange struct {
	Revision string   `json:"revision"`
	Add      []string `json:"add"`
	Remove   []string `json:"remove"`
}
