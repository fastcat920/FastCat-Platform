//go:build (!windows && !linux) || android

package uplink

import "net"

func capture() (*binding, error)    { return nil, net.ErrClosed }
func bind(uintptr, int, bool) error { return net.ErrClosed }
