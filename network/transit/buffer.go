package transit

import (
	"net"
	"sync"

	"fastcat.local/platform/network/protocol"
)

// Scratch belongs to one copy direction until its last synchronous write.
// Keep full receive capacity on unframed sockets. Never pool oversized frames.
type Scratch struct {
	data []byte
	pool *sync.Pool
}

func newPool(size int) *sync.Pool {
	pool := new(sync.Pool)
	pool.New = func() any { return &Scratch{data: make([]byte, size), pool: pool} }
	return pool
}

var (
	streams   = newPool(32 << 10)
	datagrams = newPool(65535)
	frames    = newPool(1536)
)

func Borrow(packets, framed bool) *Scratch {
	pool := streams
	if packets {
		pool = datagrams
		if framed {
			pool = frames
		}
	}
	return pool.Get().(*Scratch)
}
func (b *Scratch) Release()      { b.pool.Put(b) }
func (b *Scratch) Bytes() []byte { return b.data }

// Reader recognizes only framed UDP links, never a raw datagram socket.
type Reader struct {
	scratch *Scratch
	source  net.Conn
	framed  bool
}

func NewReader(src net.Conn, packets bool) Reader {
	frame, ok := src.(PacketConn)
	if packets && ok {
		return Reader{Borrow(true, true), frame.Conn, true}
	}
	return Reader{Borrow(packets, false), src, false}
}
func (r Reader) Release() { r.scratch.Release() }
func (r Reader) Read() ([]byte, error) {
	buf := r.scratch.data
	if r.framed {
		data, err := protocol.ReadSizedPacket(r.source, buf)
		if err != nil {
			return nil, err
		}
		return data, nil
	}
	n, err := r.source.Read(buf)
	return buf[:n], err
}
