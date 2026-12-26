package protocol

import (
	"context"
	"encoding/binary"
	"errors"
	"github.com/quic-go/quic-go"
	"io"
	"sync"
	"time"
)

// Ordered streams can carry an entire UDP payload without depending on QUIC
// datagram MTU. In particular, a 1200-byte QUIC Initial must not be truncated.
const maxPayload = 65507

func Open(ctx context.Context, c *quic.Conn, network, target string) (*quic.Stream, error) {
	s, e := c.OpenStreamSync(ctx)
	if e != nil {
		return nil, e
	}
	ok := false
	defer func() {
		if !ok {
			s.CancelRead(2)
			s.CancelWrite(2)
		}
	}()
	defer bound(ctx, s)()
	if network != "tcp" && network != "udp" {
		return nil, ErrFrame
	}
	if e = put(s, []byte(network), 3); e != nil {
		return nil, e
	}
	if e = put(s, []byte(target), 320); e != nil {
		return nil, e
	}
	var ready [1]byte
	if _, e = io.ReadFull(s, ready[:]); e != nil {
		return nil, e
	}
	if ready[0] != 1 {
		return nil, errors.New("destination unavailable")
	}
	if e = s.SetDeadline(time.Time{}); e != nil {
		return nil, e
	}
	ok = true
	return s, nil
}
func Target(s *quic.Stream) (string, string, error) {
	s.SetReadDeadline(time.Now().Add(5 * time.Second))
	defer s.SetReadDeadline(time.Time{})
	n, e := get(s, 3)
	if e != nil {
		return "", "", e
	}
	if string(n) != "tcp" && string(n) != "udp" {
		return "", "", ErrFrame
	}
	v, e := get(s, 320)
	return string(n), string(v), e
}

// Packet framing preserves UDP boundaries on a dedicated ordered QUIC stream.
// The fast datagram probe is deliberately independent of this reliable mode.
var wirePool = sync.Pool{New: func() any { return new([1538]byte) }}

func WritePacket(w io.Writer, b []byte) error {
	if len(b) == 0 || len(b) > 1536 {
		return put(w, b, maxPayload)
	}
	frame := wirePool.Get().(*[1538]byte)
	binary.BigEndian.PutUint16(frame[:2], uint16(len(b)))
	copy(frame[2:], b)
	n, err := w.Write(frame[:len(b)+2])
	wirePool.Put(frame)
	if err == nil && n != len(b)+2 {
		return io.ErrShortWrite
	}
	return err
}
func ReadPacket(r io.Reader, dst []byte) (int, error) {
	var head [2]byte
	if _, e := io.ReadFull(r, head[:]); e != nil {
		return 0, e
	}
	n := int(binary.BigEndian.Uint16(head[:]))
	if n > maxPayload || n == 0 || n > len(dst) {
		return 0, ErrFrame
	}
	return io.ReadFull(r, dst[:n])
}

// ReadSizedPacket borrows scratch for common frames. Large frames allocate
// only after the length is checked, without pinning a maximum buffer per flow.
func ReadSizedPacket(r io.Reader, scratch []byte) ([]byte, error) {
	var header [2]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return nil, err
	}
	n := int(binary.BigEndian.Uint16(header[:]))
	if n == 0 || n > maxPayload {
		return nil, ErrFrame
	}
	if n > cap(scratch) {
		scratch = make([]byte, n)
	}
	b := scratch[:n]
	_, err := io.ReadFull(r, b)
	return b, err
}
