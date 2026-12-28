package protocol

import (
	"context"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/quic-go/quic-go"
)

// TrackedStream accounts for both halves of a QUIC stream. A local FIN can
// precede the response by minutes. Timeouts may be cleared by the caller.
type TrackedStream struct {
	stream  *quic.Stream
	line    string
	done    atomic.Uint32
	release func()
}

const readDone, writeDone = 1, 2

func (s *TrackedStream) Line() string { return s.line }
func Track(s *quic.Stream, conn context.Context, line string, released func()) *TrackedStream {
	finish := sync.OnceFunc(released)
	stop := context.AfterFunc(conn, finish)
	return &TrackedStream{stream: s, line: line, release: func() { stop(); finish() }}
}

func (s *TrackedStream) mark(bit uint32) {
	prev := s.done.Or(bit)
	// Once both halves have ended, even concurrent repeat closes must
	// join the sync.OnceFunc in Track before returning to the caller.
	if prev|bit == readDone|writeDone {
		s.release()
	}
}
func terminalError(err error) bool {
	var ne net.Error
	return err != nil && !(errors.As(err, &ne) && ne.Timeout())
}
func (s *TrackedStream) Read(b []byte) (int, error) {
	n, err := s.stream.Read(b)
	if terminalError(err) {
		s.mark(readDone)
	}
	return n, err
}
func (s *TrackedStream) Write(b []byte) (int, error) {
	n, err := s.stream.Write(b)
	if terminalError(err) {
		s.mark(writeDone)
	}
	return n, err
}
func (s *TrackedStream) Close() error {
	err := s.stream.Close()
	s.mark(writeDone)
	return err
}
func (s *TrackedStream) CancelRead(code quic.StreamErrorCode) {
	s.stream.CancelRead(code)
	s.mark(readDone)
}
func (s *TrackedStream) CancelWrite(code quic.StreamErrorCode) {
	s.stream.CancelWrite(code)
	s.mark(writeDone)
}
func (s *TrackedStream) SetDeadline(t time.Time) error      { return s.stream.SetDeadline(t) }
func (s *TrackedStream) SetReadDeadline(t time.Time) error  { return s.stream.SetReadDeadline(t) }
func (s *TrackedStream) SetWriteDeadline(t time.Time) error { return s.stream.SetWriteDeadline(t) }
func (s *TrackedStream) StreamID() quic.StreamID            { return s.stream.StreamID() }
func (s *TrackedStream) Context() context.Context           { return s.stream.Context() }
