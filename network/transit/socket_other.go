//go:build !unix && !windows

package transit

import "net"

func socketReader(*net.UDPConn) func() (*Scratch, int, error) { return nil }
