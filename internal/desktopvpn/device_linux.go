//go:build !android

package desktopvpn

import (
	"context"
	"io"
	"os"
	"os/exec"
	"time"

	"golang.org/x/sys/unix"
)

// The desktop application keeps normal user permissions. A separately
// installed helper transfers one descriptor, retaining the full-route lease only.
func openAdapter() (io.ReadWriteCloser, error) {
	return fromHelper("/usr/libexec/fastcat/fcp-tun")
}
func fromHelper(helper string) (io.ReadWriteCloser, error) {
	return helperAdapter(helper, false)
}
func openFull() (io.ReadWriteCloser, error) {
	return helperAdapter("/usr/libexec/fastcat/fcp-tun", true)
}

type lease struct {
	*os.File
	channel *os.File
	done    chan struct{}
}

func (l *lease) Close() error {
	err := l.File.Close()
	l.channel.Close()
	<-l.done
	return err
}
func helperAdapter(helper string, full bool) (io.ReadWriteCloser, error) {
	pair, e := unix.Socketpair(unix.AF_UNIX, unix.SOCK_SEQPACKET|unix.SOCK_CLOEXEC, 0)
	if e != nil {
		return nil, e
	}
	channel := os.NewFile(uintptr(pair[0]), "tun-lease")
	var child *exec.Cmd
	keep := false
	defer func() {
		if !keep {
			channel.Close()
			if child != nil {
				child.Wait()
			}
		}
	}()
	tx := os.NewFile(uintptr(pair[1]), "tun-control")
	defer tx.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, helper)
	if full {
		c = exec.Command(helper, "--full")
	}
	c.ExtraFiles = []*os.File{tx}
	c.Env = []string{"LANG=C"}
	c.Dir = "/"
	if full {
		if e = c.Start(); e != nil {
			return nil, ErrUnavailable
		}
		child = c
		tx.Close()
		poll := []unix.PollFd{{Fd: int32(pair[0]), Events: unix.POLLIN}}
		for {
			n, e := unix.Poll(poll, 8000)
			if e == unix.EINTR {
				continue
			}
			if e != nil || n < 1 {
				return nil, ErrUnavailable
			}
			break
		}
	} else if e = c.Run(); e != nil {
		return nil, ErrUnavailable
	}
	tx.Close()
	control := make([]byte, unix.CmsgSpace(4))
	var marker [1]byte
	n, m, flags, _, e := unix.Recvmsg(pair[0], marker[:], control, unix.MSG_DONTWAIT|unix.MSG_CMSG_CLOEXEC)
	if e != nil {
		return nil, ErrUnavailable
	}
	headers, e := unix.ParseSocketControlMessage(control[:m])
	if e != nil || len(headers) != 1 {
		return nil, ErrUnavailable
	}
	rights, e := unix.ParseUnixRights(&headers[0])
	if e != nil || len(rights) != 1 || flags&(unix.MSG_CTRUNC|unix.MSG_TRUNC) != 0 || n != 1 || marker[0] != 1 {
		for _, fd := range rights {
			unix.Close(fd)
		}
		return nil, ErrUnavailable
	}
	if e = unix.SetNonblock(rights[0], true); e != nil {
		unix.Close(rights[0])
		return nil, e
	}
	file := os.NewFile(uintptr(rights[0]), "fastcat0")
	if full {
		keep = true
		l := &lease{file, channel, make(chan struct{})}
		go func() { c.Wait(); file.Close(); close(l.done) }()
		return l, nil
	}
	return file, nil
}
