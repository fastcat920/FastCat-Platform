package exit

import (
	"encoding/json"
	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/client"
	"github.com/quic-go/quic-go"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type countState struct {
	calls int
	body  string
}

func (p *countState) RoundTrip(r *http.Request) (*http.Response, error) {
	p.calls++
	time.Sleep(20 * time.Millisecond)
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(p.body)), Header: make(http.Header)}, nil
}
func TestConcurrentRegistration(t *testing.T) {
	var ids []string
	for i := range 32 {
		ids = append(ids, strconv.Itoa(i))
	}
	b, _ := json.Marshal(api.Snapshot{Active: ids})
	p := &countState{body: string(b)}
	n := Node{open: map[*quic.Conn]api.Claims{}, MaxStale: time.Minute, Remote: client.Client{Base: "https://mock.invalid", HTTP: &http.Client{Transport: p}}}
	start := time.Now()
	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Go(func() {
			if e := n.register(t.Context(), new(quic.Conn), api.Claims{ID: id, Expires: start.Add(time.Minute).Unix()}); e != nil {
				t.Error(e)
			}
		})
	}
	wg.Wait()
	t.Log("clients", len(n.open), "fetches", p.calls, "simulated finish", time.Since(start))
	if p.calls != 1 {
		t.Fatal("duplicate authorization refresh", p.calls)
	}
	if len(n.open) != len(ids) {
		t.Fatal("missing registration")
	}
	if err := n.sync(t.Context()); err != nil || p.calls != 2 {
		t.Fatal("scheduled refresh skipped", err)
	}
	if err := n.register(t.Context(), new(quic.Conn), api.Claims{ID: "not-yet-issued", Expires: start.Add(time.Minute).Unix()}); err == nil || p.calls != 3 {
		t.Fatal("unexpected grant", err)
	}
}
