package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestDraftCancel(t *testing.T) {
	done := make(chan struct{})
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		io.WriteString(w, `{"delta":"hello"}`+"\n")
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
			close(done)
		case <-time.After(4 * time.Second):
		}
	}))
	defer s.Close()
	m := new(Engine)
	m.c.Base = s.URL
	m.c.HTTP = s.Client()
	m.c.Token = "dummy"
	if _, err := m.draftEvent("draftStart", []byte("{}")); err != nil {
		t.Fatal(err)
	}
	if len(<-m.draftStream.events) == 0 {
		t.Fatal("missing partial")
	}
	m.stopDraft()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("still running")
	}
}
