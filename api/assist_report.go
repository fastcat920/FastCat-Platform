package api

import "slices"

// The transport has no free text, addresses, identifiers, filenames or
// request bodies. Both ends validate the same closed vocabulary.
type AssistReport struct {
	// Hints are not authority. The device verifies the next snapshot again.
	StaleList bool          `json:"stale_list,omitempty"`
	CanReset  bool          `json:"can_reset,omitempty"`
	Checks    []AssistCheck `json:"checks"`
	Events    []AssistLog   `json:"events,omitempty"`
}
type AssistCheck struct {
	Code  string `json:"code"`
	State string `json:"state"`
	MS    int64  `json:"ms,omitempty"`
}
type AssistLog struct {
	Action     string `json:"action"`
	Code       string `json:"code"`
	MinutesAgo int    `json:"minutes_ago"`
	Count      int    `json:"count"`
}

func (v AssistLog) Valid() bool {
	return v.Count >= 1 && v.Count <= 300 && v.MinutesAgo >= 0 && v.MinutesAgo < 30 &&
		slices.Contains([]string{"networkSync", "connect", "disconnect", "select", "lineCheck", "toolStatus", "network", "remote", "health", "syncTools"}, v.Action) &&
		slices.Contains([]string{"ok", "cancelled", "timeout", "no_line", "unavailable", "invalid_input", "adapter_unavailable", "proxy_conflict", "forbidden", "expired", "no_authorized_line", "check_failed", "warning"}, v.Code)
}
func (v AssistReport) Valid(scope string) bool {
	if scope != "basic" && scope != "deep" || len(v.Events) > 20 || scope != "deep" && len(v.Events) > 0 {
		return false
	}
	for _, e := range v.Events {
		if !e.Valid() {
			return false
		}
	}
	required := []string{"config", "api", "plan", "network", "selection", "vpn"}
	if scope == "deep" {
		required = append(required, "dns", "handshake")
	}
	if len(v.Checks) != len(required) {
		return false
	}
	if v.CanReset && (v.Checks[4].State != "blocked" || v.StaleList) || v.StaleList && v.Checks[4].State != "ok" {
		return false
	}
	for i, c := range v.Checks {
		if c.Code != required[i] || !slices.Contains([]string{"ok", "failed", "unknown", "blocked", "timeout", "offline"}, c.State) || c.MS < 0 || c.MS > 30000 {
			return false
		}
	}
	return true
}
