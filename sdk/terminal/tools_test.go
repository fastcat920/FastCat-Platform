package terminal

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"fastcat.local/platform/sdk/client"
)

func TestToolsAccountStorage(t *testing.T) {
	key, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	device := liveIdentity{key}
	config := `{"base":"https://example.invalid","name":"tools"}`
	m, e := New(config, device, "")
	if e != nil {
		t.Fatal(e)
	}
	defer m.Close()
	if !strings.Contains(m.Invoke("tools", ""), "error") {
		t.Fatal("requires login")
	}
	m.c.Token = "test"
	m.sess.Session.Token = "test"
	m.sess.Session.Expires = time.Now().Unix() + 300
	for _, in := range []string{
		`{"action":"mode","mode":"global"}`,
		`{"action":"auto","auto":true}`,
		`{"action":"dns","dns":"tls://1.1.1.1","noAAAA":true}`,
		`{"action":"add","host":"EXAMPLE.org.","direct":true}`,
		`{"action":"add","host":"app.example.org"}`,
		`{"action":"up","host":"app.example.org","index":1}`,
	} {
		if result := m.Invoke("toolChange", in); strings.Contains(result, "error") {
			t.Fatal(in, result)
		}
	}
	old := m.SavedSession()
	for _, in := range []string{
		`{"action":"mode","mode":"bad"}`,
		`{"action":"add","host":"example.org"}`, `{"action":"add","host":"https://example.com"}`,
		`{"action":"remove","host":"example.org","index":0}`, `{"action":"up","host":"example.org","index":-1}`,
		`{"action":"dns","dns":"127.0.0.1"}`, `{"action":"dns","dns":"tls://192.168.0.1"}`,
		`{"action":"dns","dns":"2606:4700:4700::1111","noIPv6":true}`,
	} {
		if !strings.Contains(m.Invoke("toolChange", in), "invalid_input") || m.SavedSession() != old {
			t.Fatal(in)
		}
	}
	n, e := New(config, device, old)
	if e != nil {
		t.Fatal(e)
	}
	defer n.Close()
	var v toolSettings
	if json.Unmarshal([]byte(n.Invoke("tools", "")), &v) != nil || v.Mode != "global" || !v.Auto || !v.NoAAAA || v.DNS != "tls://1.1.1.1" || len(v.Rules) != 2 || v.Rules[0].Direct {
		t.Fatal(v)
	}
	n.Invoke("toolChange", `{"action":"flip","index":0,"host":"app.example.org"}`)
	if !n.sess.Tools.Rules[0].Direct {
		t.Fatal("flip")
	}
	n.Invoke("toolChange", `{"action":"remove","index":0,"host":"app.example.org"}`)
	if len(n.sess.Tools.Rules) != 1 {
		t.Fatal("remove")
	}
	for i := 0; i < 45; i++ {
		n.Invoke("toolChange", `{"action":"auto"}`)
	}
	seen := 0
	for _, item := range n.toolEvents {
		seen += item.Count
	}
	if seen < 45 || strings.Contains(n.Invoke("toolLog", ""), "example.org") {
		t.Fatal("logs")
	}
	n.Invoke("toolLogPause", "")
	n.Invoke("toolLogClear", "")
	n.Invoke("toolChange", `{"action":"auto"}`)
	if len(n.toolEvents) != 0 {
		t.Fatal("pause")
	}
	n.Invoke("toolLogResume", "")
	for i := 0; i < 151; i++ {
		n.noteTool("connect", nil, nil)
		n.noteTool("toolStatus", map[string]any{"failed": 1}, nil)
	}
	if len(n.toolEvents) != 300 || n.logDropped != 2 || n.toolEvents[299].OK {
		t.Fatal("event bound or check result")
	}
	n.Invoke("toolLogClear", "")
	if len(n.toolEvents) != 0 {
		t.Fatal("clear")
	}
	n.clear()
	if n.sess.Tools.DNS != "" || len(n.sess.Tools.Rules) != 0 {
		t.Fatal("logout")
	}
}

func TestRouteMatches(t *testing.T) {
	for _, tc := range []struct {
		rule, host string
		want       bool
	}{
		{"EXAMPLE.org.", "a.EXAMPLE.org", true}, {"example.org", "notexample.org", false},
		{"10.1.2.3/16", "10.1.4.5", true}, {"10.1.2.3/16", "10.2.4.5", false},
		{"2001:db8::/32", "2001:db8::1", true}, {"192.0.2.1", "192.0.2.11", false},
	} {
		if (toolRule{Host: destination(tc.rule)}).matches(tc.host) != tc.want {
			t.Error(tc)
		}
	}
}
func TestToolProxyDirectSnapshot(t *testing.T) {
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(202) }))
	defer origin.Close()
	v := toolSettings{Rules: []toolRule{{Host: "127.0.0.1", Direct: true}}}
	p, e := serveProxy(v.dial(&client.Connection{}))
	if e != nil {
		t.Fatal(e)
	}
	defer p.close()
	v.Rules[0].Direct = false
	h := http.Transport{DialContext: (&net.Dialer{}).DialContext}
	req, _ := http.NewRequest("GET", origin.URL, nil)
	proxyURL, _ := req.URL.Parse("http://" + p.addr)
	h.Proxy = http.ProxyURL(proxyURL)
	defer h.CloseIdleConnections()
	res, e := (&http.Client{Transport: &h, Timeout: 3 * time.Second}).Do(req)
	if e != nil {
		t.Fatal(e)
	}
	res.Body.Close()
	if res.StatusCode != 202 {
		t.Fatal(res.StatusCode)
	}
}
