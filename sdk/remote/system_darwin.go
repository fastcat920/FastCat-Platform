//go:build darwin && !ios

package remote

import "golang.org/x/sys/unix"

func SystemVersion() string { v, _ := unix.Sysctl("kern.osproductversion"); return v }
