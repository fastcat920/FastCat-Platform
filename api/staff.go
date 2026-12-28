package api

type Staff struct {
	Avatar        []byte   `json:"avatar,omitempty"` // Only populated for the authenticated profile.
	ID            string   `json:"id"`
	Email         string   `json:"email"`
	Name          string   `json:"name"`
	Role          string   `json:"role"`
	Enabled       bool     `json:"enabled"`
	Roles         []string `json:"roles"`
	Revision      int64    `json:"revision"`
	PendingReview bool     `json:"pending_review"`
}
type StaffWrite struct {
	Email    string   `json:"email"`
	Name     string   `json:"name"`
	Role     string   `json:"role,omitempty"`
	Roles    []string `json:"roles,omitempty"`
	Password string   `json:"password"`
}

// HasRole also works with a single-role response from a previous release.
func (s Staff) HasRole(role string) bool {
	if s.Role == role || s.Role == "manager" {
		return true
	}
	for _, r := range s.Roles {
		if r == role || r == "manager" {
			return true
		}
	}
	return false
}

type StaffRoles struct {
	Roles    []string `json:"roles"`
	Revision int64    `json:"revision"`
}

type StaffAuth struct {
	Staff   Staff  `json:"staff"`
	Token   string `json:"token"`
	Expires int64  `json:"expires"`
}
type Audit struct {
	ID      string `json:"id"`
	At      int64  `json:"at"`
	Actor   string `json:"actor"`
	Role    string `json:"role"`
	Action  string `json:"action"`
	Target  string `json:"target"`
	Outcome string `json:"outcome"`
	Reason  string `json:"reason,omitempty"`
}
