package desktopvpn

import (
	"encoding/binary"
	"fastcat.local/platform/network/packet"
	"io"
	"sync"
)

// One reader and one writer. Reject invalid lengths before copying.
type framePort struct {
	io.ReadWriteCloser
	write sync.Mutex
	buf   [packet.MTU + 2]byte
}

func (p *framePort) Read(dst []byte) (int, error) {
	var size [2]byte
	if _, err := io.ReadFull(p.ReadWriteCloser, size[:]); err != nil {
		return 0, err
	}
	n := int(binary.BigEndian.Uint16(size[:]))
	if n < 1 || n > len(dst) || n > packet.MTU {
		return 0, io.ErrShortBuffer
	}
	return io.ReadFull(p.ReadWriteCloser, dst[:n])
}
func (p *framePort) Write(data []byte) (int, error) {
	if len(data) < 1 || len(data) > packet.MTU {
		return 0, io.ErrShortBuffer
	}
	p.write.Lock()
	defer p.write.Unlock()
	binary.BigEndian.PutUint16(p.buf[:], uint16(len(data)))
	copy(p.buf[2:], data)
	n, e := p.ReadWriteCloser.Write(p.buf[:2+len(data)])
	if e == nil && n != len(data)+2 {
		e = io.ErrShortWrite
	}
	if e != nil {
		return 0, e
	}
	return len(data), nil
}
