// Package retrylog summarizes repeated errors in one periodic worker.
// It does not change the timing of retries or log raw error text.
package retrylog

import (
	"fmt"
	"log"
	"time"
)

type Series struct {
	label        string
	write        func(string, ...any)
	kind, detail string
	start, last  time.Time
	repeats      int
}

func New(label string) *Series { return &Series{label: label, write: log.Printf} }
func (s *Series) Observe(err error) {
	if err == nil {
		s.Flush()
		return
	}
	s.observe(err, time.Now())
}
func (s *Series) observe(err error, now time.Time) {
	kind := fmt.Sprintf("%T", err)
	detail := err.Error()
	if s.kind == kind && s.detail == detail {
		s.repeats++
		s.last = now
		if now.Sub(s.start) >= time.Minute {
			s.summary()
			s.start = now
		}
		return
	}
	s.summary()
	s.kind, s.detail, s.start = kind, detail, now
	s.write("%s (%s)", s.label, kind)
}
func (s *Series) summary() {
	if s.repeats > 0 {
		s.write("%s (%s) repeated=%d since=%s last=%s", s.label, s.kind, s.repeats, s.start.UTC().Format(time.RFC3339), s.last.UTC().Format(time.RFC3339))
		s.repeats = 0
	}
}
func (s *Series) Flush() {
	if s.kind == "" {
		return
	}
	s.summary()
	s.kind, s.detail = "", ""
}
