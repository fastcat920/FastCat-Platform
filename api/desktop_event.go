package api

// DesktopEvent is a device-authenticated release receipt. It intentionally contains no free-form
// strings from the OS, download URLs, VPN selection or other identifying data.
type DesktopEvent struct {
	Build int64  `json:"build"`
	Step  string `json:"step"`
}

// Android can report only the in-app APK transfer. Android installation
// success is observed separately from a new session's actual build.
func (e DesktopEvent) ValidFor(platform string) bool {
	if !e.Valid() {
		return false
	}
	switch platform {
	case "android":
		return e.Step == "downloading" || e.Step == "download_failed" || e.Step == "verified"
	case "macos", "windows", "linux":
		return true
	}
	return false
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
