package terminal

import (
	"encoding/json"
	"testing"

	"fastcat.local/platform/sdk/client"
)

func TestLivePolicyAndRollback(t *testing.T) {
	m := &Engine{active: &client.Connection{}, policy: &liveTools{}}
	m.sess.Session.Device = "one"
	m.sess.Tools.Rules = []toolRule{{Host: "example.com"}}
	m.applyTools(m.sess.Tools)
	old := m.policy.dial.Load()
	body, _ := json.Marshal(map[string]any{"action": "flip", "host": "example.com"})
	if _, e := m.changeTools(body); e != nil || old == m.policy.dial.Load() || m.previousTools.Rules[0].Direct || !m.sess.Tools.Rules[0].Direct {
		t.Fatal("snapshot mutation", e)
	}
	body, _ = json.Marshal(map[string]any{"device": "two", "tools": m.previousTools})
	if _, e := m.syncTools(body); e == nil {
		t.Fatal("wrong session")
	}
	body, _ = json.Marshal(map[string]any{"device": "one", "tools": m.previousTools})
	if _, e := m.syncTools(body); e != nil || m.sess.Tools.Rules[0].Direct {
		t.Fatal("restore", e)
	}
	body, _ = json.Marshal(map[string]any{"dns": "1.1.1.1", "bootstrap": "8.8.8.8,broken"})
	result, e := checkResolvers(body)
	if e != nil || result.(map[string]any)["index"] != 2 || result.(map[string]any)["field"] != "bootstrap" {
		t.Fatal(result, e)
	}
}
