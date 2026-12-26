//go:build !windows

package main

import "os"

func userLocale() string {
	for _, key := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if s := os.Getenv(key); s != "" {
			return s
		}
	}
	return ""
}
