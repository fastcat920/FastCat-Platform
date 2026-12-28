//go:build windows

package desktopvpn

import (
	"io"
	"net"
	"sync"
	"unsafe"

	"fastcat.local/platform/network/packet"
	"golang.org/x/sys/windows"
)

// Only the administrator's System32 copy is considered. Do not search the
// current directory or extract drivers from an unprivileged client process.
var (
	dll          = windows.NewLazySystemDLL("wintun.dll")
	open         = dll.NewProc("WintunOpenAdapter")
	closeAdapter = dll.NewProc("WintunCloseAdapter")
	startSession = dll.NewProc("WintunStartSession")
	endSession   = dll.NewProc("WintunEndSession")
	readyEvent   = dll.NewProc("WintunGetReadWaitEvent")
	receive      = dll.NewProc("WintunReceivePacket")
	release      = dll.NewProc("WintunReleaseReceivePacket")
	allocate     = dll.NewProc("WintunAllocateSendPacket")
	submit       = dll.NewProc("WintunSendPacket")
	copyMem      = windows.NewLazySystemDLL("ntdll.dll").NewProc("RtlMoveMemory")
)

type ring struct {
	mu           sync.RWMutex
	dev, session uintptr
	stop, ready  windows.Handle
	once         sync.Once
}

func openAdapter() (io.ReadWriteCloser, error) {
	const ifaceName = "FastCat"
	iface, e := net.InterfaceByName(ifaceName)
	if e != nil || iface.MTU != packet.MTU {
		return nil, ErrUnavailable
	}
	for _, f := range []*windows.LazyProc{open, closeAdapter, startSession, endSession, readyEvent, receive, release, allocate, submit, copyMem} {
		if f.Find() != nil {
			return nil, ErrUnavailable
		}
	}
	name, e := windows.UTF16PtrFromString(ifaceName)
	if e != nil {
		return nil, e
	}
	dev, _, e := open.Call(uintptr(unsafe.Pointer(name)))
	if dev == 0 {
		return nil, e
	}
	port, e := startAdapter(dev)
	if e != nil {
		closeAdapter.Call(dev)
	}
	return port, e
}
func startAdapter(dev uintptr) (io.ReadWriteCloser, error) {
	for _, f := range []*windows.LazyProc{startSession, endSession, readyEvent, receive, release, allocate, submit, copyMem} {
		if f.Find() != nil {
			return nil, ErrUnavailable
		}
	}
	session, _, e := startSession.Call(dev, 4<<20)
	if session == 0 {

		return nil, e
	}
	ready, _, e := readyEvent.Call(session)
	if ready == 0 {
		endSession.Call(session)

		return nil, e
	}
	stop, e := windows.CreateEvent(nil, 1, 0, nil)
	if e != nil {
		endSession.Call(session)

		return nil, e
	}
	return &ring{dev: dev, session: session, stop: stop, ready: windows.Handle(ready)}, nil
}
func (r *ring) Read(b []byte) (int, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.session == 0 {
		return 0, io.ErrClosedPipe
	}
	for {
		var n uint32
		p, _, e := receive.Call(r.session, uintptr(unsafe.Pointer(&n)))
		if p != 0 {
			defer release.Call(r.session, p)
			if n == 0 || n > uint32(len(b)) {
				return 0, io.ErrShortBuffer
			}
			copyMem.Call(uintptr(unsafe.Pointer(&b[0])), p, uintptr(n))
			return int(n), nil
		}
		if e != windows.ERROR_NO_MORE_ITEMS {
			return 0, e
		}
		event, e := windows.WaitForMultipleObjects([]windows.Handle{r.stop, r.ready}, false, windows.INFINITE)
		if e != nil {
			return 0, e
		}
		if event != windows.WAIT_OBJECT_0+1 {
			return 0, io.ErrClosedPipe
		}
	}
}
func (r *ring) Write(b []byte) (int, error) {
	if len(b) == 0 || len(b) > 65535 {
		return 0, io.ErrShortBuffer
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.session == 0 {
		return 0, io.ErrClosedPipe
	}
	p, _, e := allocate.Call(r.session, uintptr(len(b)))
	if p == 0 {
		return 0, e
	}
	copyMem.Call(p, uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)))
	submit.Call(r.session, p)
	return len(b), nil
}
func (r *ring) Close() error {
	r.once.Do(func() {
		windows.SetEvent(r.stop)
		r.mu.Lock()
		defer r.mu.Unlock()
		endSession.Call(r.session)
		closeAdapter.Call(r.dev)
		r.session = 0
		windows.CloseHandle(r.stop)
	})
	return nil
}
