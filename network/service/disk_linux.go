package service

import "golang.org/x/sys/unix"

func diskUsage() int {
	var s unix.Statfs_t
	if unix.Statfs("/", &s) != nil {
		return 0
	}
	return pct(int64(s.Blocks-s.Bfree), int64(s.Blocks))
}
