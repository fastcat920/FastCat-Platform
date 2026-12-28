package terminal

import (
	"fastcat.local/platform/network/split"
	"sync/atomic"
	"testing"
)

func TestRuleLibraryHotSwap(t *testing.T) {
	var active atomic.Pointer[split.Library]
	cfg := split.Config{Rules: []split.Rule{{Host: "locked.example", Direct: false}}}
	settings := toolSettings{Mode: "rule"}
	match := settings.dynamicMatcher(cfg, active.Load)
	if match("new.example") {
		t.Fatal("builtin")
	}
	var objects [3][]byte
	for i, v := range [][]string{{"locked.example", "new.example"}, {"2.2.2.0/24"}, {"2001:db8::/32"}} {
		objects[i], _ = split.Pack(v)
	}
	lib, e := split.Load(objects)
	if e != nil {
		t.Fatal(e)
	}
	active.Store(lib)
	if !match("new.example") || match("locked.example") || !match("2.2.2.2") || !match("2001:db8::4") {
		t.Fatal("live swap")
	}
	settings.Mode = "global"
	if settings.dynamicMatcher(cfg, active.Load)("new.example") {
		t.Fatal("global bypass")
	}
	active.Store(nil)
	if match("new.example") {
		t.Fatal("stale cached match")
	}
}
