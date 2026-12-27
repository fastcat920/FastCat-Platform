package api

// RelayHop extends the original first relay. Each subsequent hop is
// independently pinned to a machine or an approved group snapshot.
type RelayHop struct {
	Machine string `json:"machine,omitempty"`
	Pool    string `json:"pool,omitempty"`
	Port    int    `json:"port,omitempty"`
}

type RouteInput struct {
	Delivery    string     `json:"delivery,omitempty"`
	GTMDomain   string     `json:"gtm_domain,omitempty"`
	ManagedDNS  bool       `json:"managed_dns,omitempty"`
	ExtraRelays []RelayHop `json:"extra_relays,omitempty"`
	EntryPools  []string   `json:"entry_pools,omitempty"`
	// Empty preserves the original allocate-new behavior for earlier clients.
	Landing      string        `json:"landing,omitempty"`
	SharedExit   string        `json:"shared_exit,omitempty"`
	AccessGroups []string      `json:"access_groups,omitzero"`
	ExitPool     string        `json:"exit_pool,omitempty"`
	ExitMembers  []FrontMember `json:"exit_members,omitempty"`
	ExitStrategy string        `json:"exit_strategy,omitempty"`
	RelayPool    string        `json:"relay_pool,omitempty"`
	OutletPool   string        `json:"outlet_pool,omitempty"`
	// Folder applies to newly published lines only. It never changes client groups.
	Folder string `json:"folder,omitempty"`
	// Explicit members are pinned. Pool and EntryPools follow approved changes.
	Fronts        []FrontMember `json:"fronts,omitempty"`
	FrontStrategy string        `json:"front_strategy,omitempty"`
	Outlet        string        `json:"outlet,omitempty"`
	Policy        string        `json:"policy,omitempty"`
	Key           string        `json:"key"`
	Line          string        `json:"line"`
	Revision      int64         `json:"revision"`
	Name          string        `json:"name"`
	Mode          string        `json:"mode"`
	Pool          string        `json:"pool,omitempty"`
	Relay         string        `json:"relay,omitempty"`
	Front         string        `json:"front"`
	Exit          string        `json:"exit"`
	Port          int           `json:"port"`
	RelayPort     int           `json:"relay_port,omitempty"`
	ExitPort      int           `json:"exit_port,omitempty"`
	Rate          int64         `json:"rate_bp"`
	Plans         []string      `json:"plans"`
}
type RouteNode struct {
	ServiceSlot
	Machine string `json:"machine"`
	Name    string `json:"name"`
	Address string `json:"address"`
	Version int64  `json:"version"`
	Weight  int    `json:"weight,omitempty"`
	Branch  int    `json:"branch"`
}

// A binding stores the operator-approved snapshot. A change to another
// group must not publish a saved draft or a newer policy.
type RolePool struct {
	Role  string    `json:"role"`
	Pool  FrontPool `json:"pool"`
	Order []string  `json:"order"`
}
type RouteVariant struct {
	Rank  int         `json:"rank"`
	Nodes []RouteNode `json:"nodes"`
}
type PoolRollout struct {
	Source  string `json:"source"`
	Pool    string `json:"pool"`
	Version int64  `json:"version"`
}
type RoutePlan struct {
	// Manual entry-only updates retain the published services and grants.
	EntryUpdate string      `json:"entry_update,omitempty"`
	EntryGroups []FrontPool `json:"entry_groups,omitempty"`
	// Only the controller chooses a policy alias. Grants remain scoped to Line.
	LandingSource string         `json:"landing_source,omitempty"`
	Bindings      []RolePool     `json:"bindings,omitempty"`
	Alternates    []RouteVariant `json:"alternates,omitempty"`
	Rank          int            `json:"rank,omitempty"`
	Rollout       *PoolRollout   `json:"rollout,omitempty"`
	// Set by the controller only. A pool rollout retains compatible listeners.
	SyncOf      string        `json:"sync_of,omitempty"`
	Policy      *EgressPolicy `json:"policy,omitempty"`
	Strategy    string        `json:"strategy,omitempty"`
	PoolVersion int64         `json:"pool_version,omitempty"`
	PoolName    string        `json:"pool_name,omitempty"`
	Input       RouteInput    `json:"input"`
	Line        string        `json:"line"`
	Nodes       []RouteNode   `json:"nodes"`
	Digest      string        `json:"digest"`
}
type RouteApproval struct {
	Input  RouteInput `json:"input"`
	Digest string     `json:"digest"`
}
type RouteJob struct {
	NodeNo  int64        `json:"node_no"`
	ID      string       `json:"id"`
	State   string       `json:"state"`
	Reason  string       `json:"reason"`
	Created int64        `json:"created"`
	Plan    RoutePlan    `json:"plan"`
	Report  *RouteReport `json:"report,omitempty"`
}

// A switch always targets a previously validated rank in the current job.
type RouteSwitch struct {
	Revision int64 `json:"revision"`
	Rank     int   `json:"rank"`
}
type PathEvent struct {
	Job    string `json:"job"`
	Line   string `json:"line"`
	Name   string `json:"name"`
	From   int    `json:"from"`
	To     int    `json:"to"`
	Reason string `json:"reason"`
	At     int64  `json:"at"`
}
type PathWatch struct {
	Job      string `json:"job"`
	Failures int    `json:"failures"`
	Reason   string `json:"reason"`
	Checked  int64  `json:"checked"`
}
type PathSummary struct {
	Events  []PathEvent `json:"events"`
	Watches []PathWatch `json:"watches"`
}
