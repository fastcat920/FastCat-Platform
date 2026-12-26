//go:build !linux && !windows

package desktopupdate

import (
	"fastcat.local/platform/sdk/remote"
	"os"
)

func executable() (string, string, error)                     { return "", "", ErrPlatform }
func allowedDirectory(string, int64) error                    { return ErrPlatform }
func verifyBinary(string, remote.Target, remote.Update) error { return ErrPlatform }
func packageOwner(string, string) bool                        { return false }
func packagePath(string, string) bool                         { return false }
func installPackage(string, string) error                     { return ErrPlatform }
func environment() []string                                   { return os.Environ() }
