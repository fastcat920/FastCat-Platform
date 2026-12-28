package desktopvpn

import (
	"context"
	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unsafe"
)

const (
	serviceName = "FastCatTunnel"
	pipeName    = `\\.\pipe\FastCatTunnel.v1`
)

func peer(c net.Conn, server bool) bool {
	f, ok := c.(interface{ Fd() uintptr })
	if !ok {
		return false
	}
	var pid uint32
	h := windows.Handle(f.Fd())
	if server {
		if windows.GetNamedPipeServerProcessId(h, &pid) != nil {
			return false
		}
		sc, e := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
		if e != nil {
			return false
		}
		defer windows.CloseServiceHandle(sc)
		name, _ := windows.UTF16PtrFromString(serviceName)
		sh, e := windows.OpenService(sc, name, windows.SERVICE_QUERY_STATUS)
		if e != nil {
			return false
		}
		s := mgr.Service{Handle: sh}
		defer s.Close()
		status, e := s.Query()
		return e == nil && status.State == svc.Running && status.ProcessId == pid
	}
	if windows.GetNamedPipeClientProcessId(h, &pid) != nil {
		return false
	}
	proc, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(proc)
	buf := make([]uint16, 32768)
	n := uint32(len(buf))
	if windows.QueryFullProcessImageName(proc, 0, &buf[0], &n) != nil {
		return false
	}
	exe, err := os.Executable()
	return err == nil && strings.EqualFold(windows.UTF16ToString(buf[:n]), filepath.Join(filepath.Dir(exe), "FastCat.exe"))
}
func openFull() (io.ReadWriteCloser, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, e := winio.DialPipeAccess(ctx, pipeName, windows.FILE_READ_DATA|windows.FILE_WRITE_DATA|windows.SYNCHRONIZE)
	if e != nil {
		return nil, e
	}
	var ack [1]byte
	c.SetDeadline(time.Now().Add(20 * time.Second))
	if !peer(c, true) {
		c.Close()
		return nil, ErrUnavailable
	}
	if _, e = c.Write([]byte{1}); e == nil {
		_, e = io.ReadFull(c, ack[:])
	}
	if e != nil || ack[0] != 1 {
		c.Close()
		return nil, ErrUnavailable
	}
	c.SetDeadline(time.Time{})
	return &framePort{ReadWriteCloser: c}, nil
}

// Use only a new, non-persistent adapter. Closing its owner removes the
// interface, addresses and routes, including after an unexpected service exit.
func ownedAdapter(parent context.Context) (io.ReadWriteCloser, error) {
	create := dll.NewProc("WintunCreateAdapter")
	if create.Find() != nil || closeAdapter.Find() != nil {
		return nil, ErrUnavailable
	}
	const name = "FastCatTun"
	ptr, _ := windows.UTF16PtrFromString(name)
	if _, e := net.InterfaceByName(name); e == nil {
		return nil, ErrUnavailable
	}
	dev, _, err := create.Call(uintptr(unsafe.Pointer(ptr)), uintptr(unsafe.Pointer(ptr)), 0)
	if dev == 0 {
		return nil, err
	}
	success := false
	defer func() {
		if !success {
			closeAdapter.Call(dev)
		}
	}()
	system, e := windows.GetSystemDirectory()
	if e != nil {
		return nil, e
	}
	ctx, cancel := context.WithTimeout(parent, 16*time.Second)
	defer cancel()
	// No command text or network settings come from the pipe.
	for _, args := range []string{
		"ipv4 set subinterface FastCatTun mtu=1400 store=active",
		"ipv6 set subinterface FastCatTun mtu=1400 store=active",
		"ipv4 set interface FastCatTun metric=1 store=active",
		"ipv6 set interface FastCatTun metric=1 store=active",
		"ipv4 add address FastCatTun 100.69.0.1 255.255.255.255 store=active",
		"ipv6 add address FastCatTun fd52:fc::1 store=active",
		"ipv4 set dnsservers FastCatTun static 100.69.0.2 validate=no",
		"ipv4 add route 0.0.0.0/1 FastCatTun store=active",
		"ipv4 add route 128.0.0.0/1 FastCatTun store=active",
		"ipv6 add route ::/1 FastCatTun store=active",
		"ipv6 add route 8000::/1 FastCatTun store=active",
	} {
		cmd := exec.CommandContext(ctx, filepath.Join(system, "netsh.exe"), append([]string{"interface"}, strings.Fields(args)...)...)
		cmd.Dir = system
		if e := cmd.Run(); e != nil {
			return nil, e
		}
	}
	port, e := startAdapter(dev)
	if e != nil {
		return nil, e
	}
	success = true
	return port, nil
}
func serve(ctx context.Context, c net.Conn) {
	defer c.Close()
	c.SetDeadline(time.Now().Add(5 * time.Second))
	var hello [1]byte
	if ctx.Err() != nil || !peer(c, false) {
		return
	}
	if _, e := io.ReadFull(c, hello[:]); e != nil || hello[0] != 1 {
		return
	}
	c.SetDeadline(time.Time{})
	port, e := ownedAdapter(ctx)
	if e != nil {
		return
	}
	defer port.Close()
	if _, e = c.Write([]byte{1}); e != nil {
		return
	}
	wire := &framePort{ReadWriteCloser: c}
	done := make(chan struct{}, 2)
	run := func(dst io.Writer, src io.Reader) {
		defer func() { done <- struct{}{} }()
		io.CopyBuffer(dst, src, make([]byte, 65535))
	}
	go run(port, wire)
	go run(wire, port)
	select {
	case <-ctx.Done():
	case <-done:
		return
	}
}

type tunnelService struct{}

func (tunnelService) Execute(_ []string, requests <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	status <- svc.Status{State: svc.StartPending}
	l, e := winio.ListenPipe(pipeName, &winio.PipeConfig{SecurityDescriptor: "D:P(A;;GA;;;SY)(A;;GA;;;BA)(A;;0x12019b;;;IU)", InputBufferSize: 262144, OutputBufferSize: 262144})
	if e != nil {
		return false, 1
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	defer l.Close()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			c, e := l.Accept()
			if e != nil {
				return
			}
			serve(ctx, c)
		}
	}()
	running := svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	status <- running
	for {
		select {
		case <-done:
			return false, 1
		case req := <-requests:
			switch req.Cmd {
			case svc.Interrogate:
				status <- running
			case svc.Stop, svc.Shutdown:
				status <- svc.Status{State: svc.StopPending}
				cancel()
				l.Close()
				<-done
				return false, 0
			}
		}
	}
}
func RunService() error { return svc.Run(serviceName, tunnelService{}) }
