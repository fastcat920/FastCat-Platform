package main

import (
	"fastcat.local/platform/internal/strictjson"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const prefsMax = 8 << 20

// Only the previous FastCat app's own preferences in the current account.
// Do not search profiles, inspect other applications, or accept a file path
// from a deep link, the API or command line. Honor XDG's legacy fallback.
func oldAppDirectory(platform, base string) string {
	if !filepath.IsAbs(base) {
		return ""
	}
	switch platform {
	case "windows":
		return filepath.Join(base, "com.follow", "FastCat")
	case "linux":
		path := filepath.Join(base, "com.fastcat.app")
		if _, e := os.Lstat(path); os.IsNotExist(e) {
			path = filepath.Join(base, "FastCat")
		}
		return path
	}
	return ""
}

func oldAppPreferences(dir string) string {
	if dir == "" {
		return ""
	}
	item, e := os.Lstat(dir)
	if e != nil || !item.IsDir() {
		return ""
	}
	path := filepath.Join(dir, "shared_preferences.json")
	info, e := os.Lstat(path)
	if e != nil || !info.Mode().IsRegular() || info.Size() < 1 || info.Size() > prefsMax {
		return ""
	}
	return path
}

// The value is read only after the user chooses to continue on this device.
func readOldAppLogin(path string) string {
	info, e := os.Lstat(path)
	if e != nil || !info.Mode().IsRegular() || info.Size() > prefsMax {
		return ""
	}
	f, e := os.Open(path)
	if e != nil {
		return ""
	}
	defer f.Close()
	opened, e := f.Stat()
	if e != nil || !os.SameFile(info, opened) {
		return ""
	}
	data, e := io.ReadAll(io.LimitReader(f, prefsMax+1))
	if e != nil {
		return ""
	}
	defer clear(data)
	v, e := strictjson.Value(data, prefsMax)
	fields, ok := v.(map[string]any)
	if !ok || e != nil {
		return ""
	}
	token, _ := fields["flutter.xboard_token"].(string)
	if len(token) < 32 || len(token) > 4096 || strings.TrimSpace(token) != token {
		return ""
	}
	return token
}

func (a *app) legacyFile() string {
	if a.lab || a.status.Logged || !a.status.Remote.LegacyLogin || a.saved.LegacyDone || a.legacyUnavailable {
		return ""
	}
	var base string
	switch runtime.GOOS {
	case "linux":
		base = os.Getenv("XDG_DATA_HOME")
		if !filepath.IsAbs(base) {
			home, e := os.UserHomeDir()
			if e != nil {
				return ""
			}
			base = filepath.Join(home, ".local", "share")
		}
	case "windows":
		base, _ = os.UserConfigDir()
	}
	return oldAppPreferences(oldAppDirectory(runtime.GOOS, base))
}
