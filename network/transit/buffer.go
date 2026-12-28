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
	smallStreams = newPool(8 << 10)
	streams      = newPool(32 << 10)
	datagrams    = newPool(65535)
	frames       = newPool(1536)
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

// Reader distinguishes framed links, connected UDP sockets and byte streams.
type Reader struct {
	lease   protocol.FrameLease
	scratch *Scratch
	source  net.Conn
	framed  bool
	grow    bool
	socket  func() (*Scratch, int, error)
}

func NewReader(src net.Conn, packets bool) Reader {
	frame, ok := src.(PacketConn)
	if packets && ok {
		return Reader{scratch: Borrow(true, true), source: frame.Conn, framed: true}
	}
	if udp, ok := src.(*net.UDPConn); ok && packets && udp.RemoteAddr() != nil {
		if read := socketReader(udp); read != nil {
			return Reader{socket: read}
		}
	}
	if !packets {
		return Reader{scratch: smallStreams.Get().(*Scratch), source: src}
	}
	return Reader{scratch: Borrow(true, false), source: src}
}
func (r *Reader) Release() {
	r.lease.Release()
	if r.scratch != nil {
		r.scratch.Release()
		r.scratch = nil
	}
}

// Read returns a view valid until the next Read or Release.
func (r *Reader) Read() ([]byte, error) {
	if r.socket != nil {
		r.Release()
		b, n, e := r.socket()
		r.scratch = b
		if e != nil {
			return nil, e
		}
		return b.data[:n], nil
	}
	// Grow only after the previous slice has been consumed.
	if r.grow {
		r.Release()
		r.scratch = Borrow(false, false)
		r.grow = false
	}
	buf := r.scratch.data
	if r.framed {
		data, err := r.lease.Read(r.source, buf)
		if err != nil {
			return nil, err
		}
		return data, nil
	}
	n, err := r.source.Read(buf)
	r.grow = n == len(buf) && r.scratch.pool == smallStreams
	return buf[:n], err
}
