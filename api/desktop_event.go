package api

// DesktopEvent is device-authenticated. It intentionally contains no free-form
// strings from the OS, download URLs, VPN selection or other identifying data.
type DesktopEvent struct {
	Build int64  `json:"build"`
	Step  string `json:"step"`
}

func (e DesktopEvent) Valid() bool {
	if e.Build < 1 || e.Build > 2100000000 {
		return false
	}
	switch e.Step {
	case "downloading", "download_failed", "verified", "installing", "installed", "install_failed", "rollback", "restoring", "restored", "restore_failed":
		return true
	}
	return false
}
