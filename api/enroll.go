package api

type EnrollRequest struct {
	ID   string `json:"id"`
	Role string `json:"role"`
}
type Invitation struct {
	Token   string `json:"token"`
	Expires int64  `json:"expires"`
}
type Redeem struct {
	Token string `json:"token"`
	CSR   []byte `json:"csr"`
}
type Identity struct {
	ID       string `json:"id"`
	Role     string `json:"role"`
	Secret   string `json:"secret"`
	Leaf     []byte `json:"leaf"`
	Root     []byte `json:"root"`
	GrantKey []byte `json:"grant_key"`
}

func AgentName(id, role string) string { return id + "." + role + ".agents.fastcat.invalid" }
