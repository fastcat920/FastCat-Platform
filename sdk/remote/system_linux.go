//go:build linux && !android

package remote

import (
	"os"
	"strings"
)

func SystemVersion() string {
	b, _ := os.ReadFile("/proc/sys/kernel/osrelease")
	s, _, _ := strings.Cut(strings.TrimSpace(string(b)), "-")
	return s
}
