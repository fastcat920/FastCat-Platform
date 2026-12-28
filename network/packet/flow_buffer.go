package packet

import (
	"bytes"
	"io"
	"sync"

	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/adapters/gonet"
	"gvisor.dev/gvisor/pkg/waiter"
)

var smallScratch = sync.Pool{New: func() any { return new([4096]byte) }}
var streamScratch = sync.Pool{New: func() any { return new([16 << 10]byte) }}

func copyStream(dst io.Writer, src io.Reader) (int64, error) {
	if w, ok := src.(io.WriterTo); ok {
		return w.WriteTo(dst)
	}
	if r, ok := dst.(io.ReaderFrom); ok {
		return r.ReadFrom(src)
	}
	small := smallScratch.Get().(*[4096]byte)
	var total int64
	for {
		n, e := src.Read(small[:])
		if n > 0 {
			m, err := dst.Write(small[:n])
			total += int64(m)
			if err != nil || m != n {
				smallScratch.Put(small)
				if err == nil {
					err = io.ErrShortWrite
				}
				return total, err
			}
		}
		if e != nil {
			smallScratch.Put(small)
			if e == io.EOF {
				e = nil
			}
			return total, e
		}
		// TCP may return one MTU per Read even on a fast stream.
		// Promote on cumulative progress as well as a large initial read.
		if total >= int64(len(small)) || n >= 1200 {
			break
		}
	}
	smallScratch.Put(small)
	b := streamScratch.Get().(*[16 << 10]byte)
	defer streamScratch.Put(b)
	n, e := io.CopyBuffer(dst, src, b[:])
	return total + n, e
}

// Read directly into a growable writer so reassembled packets are never
// truncated. Only the uplink goroutine reads the endpoint. DNS still uses
// gonet deadlines. The downlink closes stop on shutdown or timeout.
type localDatagram struct {
	*gonet.UDPConn
	ep    tcpip.Endpoint
	queue *waiter.Queue
}

func (c localDatagram) pump(stop <-chan struct{}, send func([]byte) bool) {
	entry, notify := waiter.NewChannelEntry(waiter.ReadableEvents)
	c.queue.EventRegister(&entry)
	defer c.queue.EventUnregister(&entry)
	var b bytes.Buffer
	b.Grow(1536)
	for {
		b.Reset()
		result, err := c.ep.Read(&b, tcpip.ReadOptions{})
		if _, blocked := err.(*tcpip.ErrWouldBlock); blocked {
			select {
			case <-stop:
				return
			case <-notify:
				continue
			}
		}
		if err != nil || result.Total != b.Len() || (b.Len() > 0 && !send(b.Bytes())) {
			return
		}
		if b.Cap() > 8192 {
			b = bytes.Buffer{}
		}
	}
}
