//go:build !windows

package client

import (
	"golang.org/x/sys/unix"
	"os"
)

func tryRuleLock(f *os.File) bool { return unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB) == nil }
