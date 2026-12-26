package exit_test

import (
	"context"
	"encoding/json"
	"fastcat.local/platform/api"
	"fastcat.local/platform/network/exit"
	"fastcat.local/platform/sdk/client"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

type mockPanel struct {
	delay time.Duration
	count int
	sum   int64
}

func (m *mockPanel) RoundTrip(r *http.Request) (*http.Response, error) {
	var batch []api.Usage
	if err := json.NewDecoder(r.Body).Decode(&batch); err != nil {
		return nil, err
	}
	r.Body.Close()
	m.count++
	for _, u := range batch {
		m.sum += u.Up + u.Down
	}
	time.Sleep(m.delay)
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("{\"ok\":true}")), Header: make(http.Header)}, nil
}
func TestSpoolBaseline(t *testing.T) {
	for _, delay := range []time.Duration{0, 20 * time.Millisecond} {
		m := &mockPanel{delay: delay}
		l := exit.Ledger{Dir: t.TempDir(), Remote: client.Client{Base: "https://example.invalid", HTTP: &http.Client{Transport: m}}}
		start := time.Now()
		for range 100 {
			if e := l.Record("test", 530, 1200); e != nil {
				t.Fatal(e)
			}
		}
		elapsed := time.Since(start)
		files, e := os.ReadDir(l.Dir)
		if e != nil {
			t.Fatal(e)
		}
		start = time.Now()
		if e = l.Flush(context.Background()); e != nil {
			t.Fatal(e)
		}
		flush := time.Since(start)
		t.Logf("simulated=%v files=%d wrote=%s flushed=%s requests=%d received=%d", delay, len(files), elapsed, flush, m.count, m.sum)
		if m.count != 2 || m.sum != 173000 {
			t.Fatal("counts")
		}
	}
}

type oldPanel struct{ arrays, singles int }

func (m *oldPanel) RoundTrip(r *http.Request) (*http.Response, error) {
	defer r.Body.Close()
	data, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, err
	}
	status, body := 200, "{\"ok\":true}"
	if data[0] == '[' {
		m.arrays++
		status, body = 400, "{\"code\":\"invalid_input\"}"
		if m.arrays == 1 {
			status, body = 500, "{}"
		}
	} else {
		m.singles++
	}
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
}
func TestLegacyAndUncertainReceipt(t *testing.T) {
	m := new(oldPanel)
	l := exit.Ledger{Dir: t.TempDir(), Remote: client.Client{Base: "https://example.invalid", HTTP: &http.Client{Transport: m}}}
	for i := range 2 {
		for range 3 {
			if err := l.Record("grant", 1, 2); err != nil {
				t.Fatal(err)
			}
		}
		if i == 0 {
			if l.Flush(t.Context()) == nil {
				t.Fatal("ambiguous error accepted")
			}
			files, err := os.ReadDir(l.Dir)
			if err != nil || len(files) != 3 || m.singles != 0 {
				t.Fatal("lost pending receipts")
			}
		}
		if err := l.Flush(t.Context()); err != nil {
			t.Fatal(err)
		}
		if files, err := os.ReadDir(l.Dir); err != nil || len(files) != 0 {
			t.Fatal("unexpected receipts")
		}
	}
	if m.arrays != 2 || m.singles != 6 {
		t.Fatal(m)
	}
}
