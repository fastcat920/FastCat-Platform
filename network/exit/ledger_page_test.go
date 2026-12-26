package exit

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/client"
)

type pagePanel struct {
	calls, failAt int
	attempts      map[string]int
	accepted      map[string]api.Usage
	lost          []api.Usage
	inject        func()
}

func (p *pagePanel) RoundTrip(r *http.Request) (*http.Response, error) {
	defer r.Body.Close()
	data, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, err
	}
	var batch []api.Usage
	if len(data) > 0 && data[0] == '[' {
		err = json.Unmarshal(data, &batch)
	} else {
		batch = make([]api.Usage, 1)
		err = json.Unmarshal(data, &batch[0])
	}
	if err != nil || len(batch) == 0 || len(batch) > 64 || r.URL.Path != "/v1/agent/usage" {
		return nil, fmt.Errorf("invalid batch %d: %v", len(batch), err)
	}
	p.calls++
	if p.inject != nil {
		p.inject()
		p.inject = nil
	}
	for _, u := range batch {
		p.attempts[u.ID]++
		if old, ok := p.accepted[u.ID]; ok && old != u {
			return nil, fmt.Errorf("changed receipt %s", u.ID)
		}
		p.accepted[u.ID] = u
	}
	if p.calls == p.failAt {
		p.lost = batch
		return nil, io.ErrUnexpectedEOF
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("{\"ok\":true}")), Header: make(http.Header)}, nil
}

func TestLedgerPagedReplay(t *testing.T) {
	p := &pagePanel{failAt: ledgerPageSize/64 + 2, attempts: map[string]int{}, accepted: map[string]api.Usage{}}
	l := Ledger{Dir: t.TempDir(), Remote: client.Client{Base: "https://example.invalid", HTTP: &http.Client{Transport: p}}}
	const count = 4*ledgerPageSize + 7
	for i := range count {
		u := api.Usage{ID: fmt.Sprintf("%032x", i), Grant: "grant", Up: int64(i + 1), Down: 1}
		data, err := json.Marshal(u)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(l.Dir, u.ID+".json"), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	p.inject = func() {
		if err := l.Record("late", 77, 33); err != nil {
			t.Fatal(err)
		}
	}
	if err := l.Flush(t.Context()); err == nil || len(p.lost) != 64 {
		t.Fatal("expected lost acknowledgement", err, len(p.lost))
	}
	for _, u := range p.lost {
		src, err := os.ReadFile(filepath.Join(l.Dir, u.ID+".json"))
		expected, _ := json.Marshal(u)
		if err != nil || !bytes.Equal(bytes.TrimSpace(src), expected) {
			t.Fatal("unacknowledged receipt lost or altered", u.ID, err)
		}
	}
	// Simulate restart, including a corrupt receipt and an incomplete write.
	restart := Ledger{Dir: l.Dir, Remote: l.Remote}
	for _, name := range []string{"bad.json", "open.json.tmp"} {
		if err := os.WriteFile(filepath.Join(l.Dir, name), []byte("{"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for range 3 {
		if err := restart.Flush(t.Context()); err == nil || !strings.Contains(err.Error(), "invalid usage batch retained") {
			t.Fatal("expected damaged receipt report", err)
		}
	}
	files, err := os.ReadDir(l.Dir)
	if err != nil || len(files) != 2 || files[0].Name() != "bad.json" || files[1].Name() != "open.json.tmp" {
		t.Fatal("unexpected pending files", len(files), err)
	}
	if len(p.accepted) != count+1 {
		t.Fatal("missing receipts", len(p.accepted))
	}
	for _, u := range p.lost {
		if p.attempts[u.ID] != 2 {
			t.Fatal("not replayed", u.ID)
		}
	}
	var total int64
	for _, u := range p.accepted {
		total += u.Up + u.Down
	}
	if total != count*(count+1)/2+count+110 {
		t.Fatal("incorrect deduplicated total", total)
	}
}

func TestLedgerPagedDiagnosticStrict(t *testing.T) {
	l := Ledger{Dir: t.TempDir()}
	if err := l.upload(t.Context(), []byte("permit")); err == nil {
		t.Fatal("empty diagnostic spool accepted")
	}
	if err := os.WriteFile(filepath.Join(l.Dir, "pending.tmp"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := l.upload(t.Context(), []byte("permit")); err == nil {
		t.Fatal("temporary file accepted")
	}
	if err := l.Record("trial", 1, 1); err != nil {
		t.Fatal(err)
	}
	if err := l.upload(t.Context(), []byte("permit")); err == nil {
		t.Fatal("multiple entries accepted")
	}
}
