//go:build windows

package transit

import "net"

// RawConn.Read on Windows parks via an overlapped zero-byte MSG_PEEK
// for datagrams. Only borrow after readiness. Use UDPConn.Read for the
// actual receive so cancellation and deadlines still go through IOCP.
// A connected socket has exactly one reader throughout the flow.
func socketReader(c *net.UDPConn) func() (*Scratch, int, error) {
	raw, err := c.SyscallConn()
	if err != nil {
		return nil
	}
	var polled bool
	ready := func(uintptr) bool {
		if polled {
			return true
		}
		polled = true
		return false
	}
	return func() (*Scratch, int, error) {
		polled = false
		if err := raw.Read(ready); err != nil {
			return nil, 0, err
		}
		b := Borrow(true, false)
		n, err := c.Read(b.data)
		return b, n, err
	}
}
