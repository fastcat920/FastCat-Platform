//go:build !windows

package main

import (
	"os"
	"strings"
)

func userLocale() string {
	for _, key := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if s := os.Getenv(key); s != "" {
			return s
		}
	}
	return ""
}

func deviceOSVersion() string {
	// Avoid transmitting host names or custom kernel strings.
	b, _ := os.ReadFile("/etc/os-release")
	for _, line := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(line, "VERSION_ID="); ok {
			v = strings.Trim(v, "\"'")
			if len(v) > 24 || strings.Trim(v, "0123456789.") != "" {
				return ""
			}
			return v
		}
	}
	return ""
}
