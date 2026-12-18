package api

import "encoding/json"

type PlanName struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type LineSettings struct {
	Revision int64    `json:"revision"`
	Enabled  bool     `json:"enabled"`
	RateBP   int64    `json:"rate_bp"`
	Plans    []string `json:"plans"`
	Name     string   `json:"name"`
}

type ManagedLine struct {
	LineSettings
	ID         string `json:"id"`
	Address    string `json:"address"`
	ServerName string `json:"server_name"`
	Agent      string `json:"agent"`
	Available  bool   `json:"available"`
}

// LegacyRemoval is the current impact of retiring one single-role resource.
// Line and Agent IDs can be identical, so the preview is bound to the kind.
type LegacyRemoval struct {
	Kind     string           `json:"kind"`
	ID       string           `json:"id"`
	Name     string           `json:"name"`
	Revision int64            `json:"revision"`
	Enabled  bool             `json:"enabled"`
	Plans    int              `json:"plans"`
	Agents   []LegacyAgentRef `json:"agents"`
	Lines    []LegacyLineRef  `json:"lines"`
	Peers    []string         `json:"peers"`
	Cloud    bool             `json:"cloud"`
	Digest   string           `json:"digest"`
}
type LegacyAgentRef struct {
	ID     string `json:"id"`
	Role   string `json:"role"`
	Shared bool   `json:"shared"`
}
type LegacyLineRef struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
}
type LegacyConfirmation struct {
	ID     string `json:"id"`
	Digest string `json:"digest"`
}

type NetworkInventory struct {
	Plans      []PlanName    `json:"plans"`
	Lines      []ManagedLine `json:"lines"`
	Enrollment bool          `json:"enrollment"`
}
type DeploymentRevision struct {
	Revision int64           `json:"revision"`
	Role     string          `json:"role"`
	Listen   string          `json:"listen"`
	Spec     json.RawMessage `json:"spec"`
	Created  int64           `json:"created"`
}
type ReleasePreview struct {
	Agent    string   `json:"agent"`
	Role     string   `json:"role"`
	Revision int64    `json:"revision"`
	Listen   string   `json:"listen"`
	Affected []string `json:"affected"`
	Digest   string   `json:"digest"`
}
type ApplyDeployment struct {
	Deployment
	Digest string `json:"digest"`
}
type MemberFilter struct {
	Query string `json:"query"`
	State string `json:"state"`
	After string `json:"after"`
}
type MemberInfo struct {
	ID        string `json:"id"`
	Email     string `json:"email"`
	Plan      string `json:"plan"`
	Expires   int64  `json:"expires"`
	Suspended bool   `json:"suspended"`
	Closed    bool   `json:"closed"`
	Revision  int64  `json:"revision"`
	Devices   int    `json:"devices"`
}
type MemberPage struct {
	Members []MemberInfo `json:"members"`
	Next    string       `json:"next"`
}
type MemberAction struct {
	Device   string `json:"device,omitempty"`
	Revision int64  `json:"revision"`
	Action   string `json:"action"`
	Reason   string `json:"reason"`
}
type IdentityRequest struct {
	Email    string `json:"email"`
	Password string `json:"password,omitempty"`
}
type IdentityProof struct {
	Email    string `json:"email"`
	Password string `json:"password"`
	Code     string `json:"code"`
}
type Avatar struct {
	Image []byte `json:"image"`
}

type CloseAccount struct {
	Password string `json:"password"`
	Confirm  bool   `json:"confirm"`
}

type Registration struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	SessionUntil int64  `json:"session_until"`
	Revoked      bool   `json:"revoked"`
}
type RecentOrder struct {
	ID      string `json:"id"`
	Created int64  `json:"created"`
	Payable int64  `json:"payable"`
	State   string `json:"state"`
}
type MemberActivity struct {
	Limit   int            `json:"limit"`
	Web     int            `json:"web"`
	Usage   int64          `json:"usage"`
	Quota   int64          `json:"quota"`
	Devices []Registration `json:"devices"`
	Orders  []RecentOrder  `json:"orders"`
}
type OperationalCounts struct {
	ActiveSessions int64 `json:"active_sessions"`
	ActiveGrants   int64 `json:"active_grants"`
	Available      int64 `json:"available"`
	Enabled        int64 `json:"enabled"`
	Traffic        int64 `json:"traffic"`
	Metered        int64 `json:"metered"`
	Hosts          int64 `json:"hosts"`
	Unhealthy      int64 `json:"unhealthy"`
}
