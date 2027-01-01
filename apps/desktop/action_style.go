package main

import "strings"

// Native controls measure their label first. This is a floor in logical
// pixels, including padding, not a limit on translated or large type.
func (r item) minHeight() int {
	switch {
	case r.kind == "metric":
		return fcHeightFeature
	case r.toolbar:
		return fcHeightIcon
	case r.period != nil || r.hasCaption():
		return fcHeightDetail
	case r.menuRow && r.id == "lines" || r.routeRow():
		return fcHeightNode
	case r.menuRow:
		return fcHeightMenu
	case r.detail == "device-remove" || strings.HasPrefix(r.id, "noticeRotate:"):
		return fcHeightSmall
	case strings.HasPrefix(r.id, "routing-mode:") || strings.HasPrefix(r.detail, "tab-"):
		return fcHeightMedium
	case r.kind == "primary" || r.kind == "nav" || r.id == "logout" || r.id == "closeAccount" || r.id == "close-account" || r.id == "advance" || r.id == "withdraw":
		return fcHeightAction
	default:
		return fcHeightMedium
	}
}

// Keep native radios, menu rows, the connection button and badge controls
// independent of the action style, even when selected.
func (r item) capsule() bool {
	return r.record == nil && (r.kind == "button" || r.kind == "primary") && !r.badged() &&
		!r.menuRow && !r.routeRow() && r.period == nil && !r.powerButton() &&
		!strings.HasPrefix(r.id, "routing-mode:") &&
		!strings.HasPrefix(r.detail, "tab-") && !strings.HasPrefix(r.detail, "banner-")
}

func (r item) destructive() bool {
	switch r.id {
	case "yes":
		return r.detail == "confirm-danger"
	case "logout", "closeAccount", "close-account", "noticeUnlink", "tool:toolLogClear":
		return true
	}
	return r.id == "receiptCancel" || strings.HasPrefix(r.id, "remove:") || strings.HasPrefix(r.id, "cancel:") || strings.HasPrefix(r.id, "tool:remove:")
}
