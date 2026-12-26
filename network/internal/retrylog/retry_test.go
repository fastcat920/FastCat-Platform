package retrylog

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestSummary(t *testing.T) {
	var lines []string
	s := New("sync")
	s.write = func(f string, args ...any) { lines = append(lines, fmt.Sprintf(f, args...)) }
	start := time.Unix(100, 0)
	for i := range 14 {
		s.observe(errors.New("sensitive-1"), start.Add(time.Duration(i)*5*time.Second))
	}
	s.observe(errors.New("sensitive-2"), start.Add(70*time.Second))
	s.observe(errors.New("sensitive-2"), start.Add(75*time.Second))
	s.Observe(nil)
	s.Observe(nil)
	s.observe(errors.New("sensitive-2"), start.Add(80*time.Second))
	s.Flush()
	if len(lines) != 6 || !strings.Contains(lines[1], "repeated=12 ") || !strings.Contains(lines[2], "repeated=1 ") || !strings.Contains(lines[4], "repeated=1 ") || strings.Contains(strings.Join(lines, " "), "sensitive") {
		t.Fatal(lines)
	}
}
