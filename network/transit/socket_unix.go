//go:build unix

package transit

import (
	"net"
	"syscall"
)

// Borrow only during a nonblocking syscall and synchronous forwarding.
// RawConn.Read parks in the Go poller without holding a 64 KiB buffer.
func socketReader(c *net.UDPConn) func() (*Scratch, int, error) {
	raw, err := c.SyscallConn()
	if err != nil {
		return nil
	}
	var b *Scratch
	var n int
	var readErr error
	receive := func(fd uintptr) bool {
		b = Borrow(true, false)
		for {
			n, readErr = syscall.Read(int(fd), b.data)
			if readErr != syscall.EINTR {
				break
			}
		}
		if readErr == syscall.EAGAIN || readErr == syscall.EWOULDBLOCK {
			b.Release()
			b = nil
			return false
		}
		return true
	}
	return func() (*Scratch, int, error) {
		b = nil
		if e := raw.Read(receive); e != nil {
			return b, 0, e
		}
		return b, n, readErr
	}
}
