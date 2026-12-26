package policy

import "testing"

func TestOfflinePreview(t *testing.T) {
	c := Config{Default: "direct", Rules: []Rule{{Priority: 2, Domain: "example.org", Network: "tcp", Action: "pool:eu"}, {Priority: 1, Prefix: "1.1.1.0/24", Network: "tcp", Action: "deny"}, {Priority: 3, Domain: "example.org", Action: "dns:1.1.1.1:53"}}}
	for _, tc := range []struct {
		mode, hint, desired, needs string
		priority                   int
	}{{"tcp", "", "", "ip", 1}, {"tcp", "1.1.1.1", "deny", "", 1}, {"tcp", "8.8.8.8", "pool:eu", "", 2}, {"udp", "", "direct", "", 0}} {
		v, e := Simulate(c, tc.mode, "www.Example.org", tc.hint, 443)
		if e != nil || v.Action != tc.desired || v.Depends != tc.needs || v.Priority != tc.priority || tc.needs == "" && v.Resolver != 3 {
			t.Fatalf("preview %+v = %+v %v", tc, v, e)
		}
	}
	if _, e := Simulate(c, "tcp", "https://example.org", "", 443); e == nil {
		t.Fatal("URL accepted")
	}
	if c.Rules[0].Action != "pool:eu" {
		t.Fatal("mutated policy")
	}
}
