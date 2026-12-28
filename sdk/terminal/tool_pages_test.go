package terminal

import (
	"context"
	"encoding/json"
	"testing"

	"fastcat.local/platform/api"
)

func TestToolPages(t *testing.T) {
	m := new(Engine)
	apply := func(ok bool, body string) {
		t.Helper()
		old, _ := json.Marshal(m.sess.Tools)
		_, e := m.changeTools(json.RawMessage(body))
		if (e == nil) != ok {
			t.Fatalf("%s: %v", body, e)
		}
		now, _ := json.Marshal(m.sess.Tools)
		if !ok && string(old) != string(now) {
			t.Fatal("invalid edit modified saved data")
		}
	}
	apply(true, `{"action":"dns","dns":" 1.1.1.1\n\n tls://dns.example.org ","fallback":"https://1.0.0.1","bootstrap":"8.8.8.8","dnsDisabled":true}`)
	v := m.sess.Tools
	if v.DNS != "1.1.1.1,tls://dns.example.org" || v.Fallback != "https://1.0.0.1" || v.Bootstrap != "8.8.8.8" || !v.DNSDisabled {
		t.Fatal(v)
	}
	apply(false, `{"action":"dns","dns":"1.1.1.1","bootstrap":"tls://resolver.example.org"}`)
	apply(false, `{"action":"dns","dns":"1.1.1.1","fallback":"127.0.0.1"}`)
	apply(false, `{"action":"dns","dns":"1.1.1.1,1.1.1.2,1.1.1.3,1.1.1.4,1.1.1.5"}`)
	apply(true, `{"action":"add","host":"example.org"}`)
	apply(true, `{"action":"add","host":"192.0.2.1"}`)
	apply(false, `{"action":"edit","previous":"stale.org","index":0,"host":"new.example.org"}`)
	apply(false, `{"action":"edit","previous":"example.org","index":0,"host":"192.0.2.1"}`)
	apply(true, `{"action":"edit","previous":"example.org","index":0,"host":"Sub.Example.org","direct":true}`)
	apply(true, `{"action":"down","index":0,"host":"sub.example.org"}`)
	apply(false, `{"action":"down","index":1,"host":"sub.example.org"}`)
	if !m.sess.Tools.Rules[1].Direct || !m.sess.Tools.Rules[1].matches("www.sub.example.org") {
		t.Fatal(m.sess.Tools.Rules)
	}
	apply(true, `{"action":"dns"}`)
	if m.sess.Tools.Fallback != "" || m.sess.Tools.Bootstrap != "" || m.sess.Tools.DNSDisabled || len(m.sess.Tools.Rules) != 2 {
		t.Fatal("reset leaked to routing")
	}
}

func TestMediaSelection(t *testing.T) {
	all := []api.DiagnosticTarget{{Name: "First"}, {Name: "Second"}}
	for _, invalid := range [][]string{{}, {"unknown"}, {"Second", "Second"}} {
		if _, err := selectedChecks(all, invalid); err == nil {
			t.Fatal(invalid)
		}
	}
	got, err := selectedChecks(all, []string{"Second"})
	if err != nil || len(got) != 1 || got[0].Name != "Second" {
		t.Fatal(got, err)
	}
}

func TestStopToolDoesNotNeedEngineLock(t *testing.T) {
	m := new(Engine)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	m.stopTool.Store(&cancel)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Invoke("stopTool", "")
	if ctx.Err() == nil {
		t.Fatal("probe was not cancelled")
	}
}
