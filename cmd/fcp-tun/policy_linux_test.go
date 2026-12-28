//go:build !android

package main

import (
	"errors"
	"os"
	"testing"
)

// Only the isolated test binary substitutes the missing systemd service.
func TestMain(m *testing.M) {
	if len(os.Args) == 2 && (os.Args[1] == "--full" || os.Args[1] == "--reject") {
		if setup(true, func() error {
			if os.Args[1] == "--reject" {
				return errors.New("DNS rejected")
			}
			return nil
		}) != nil {
			os.Exit(1)
		}
		return
	}
	os.Exit(m.Run())
}
