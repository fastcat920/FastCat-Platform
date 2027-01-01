package split

import "testing"

func TestDirectResolvedPrecedence(t *testing.T) {
	for _, entry := range []struct {
		rules []Rule
		want  bool
	}{
		{[]Rule{{Host: "example.org", Direct: true}}, true},
		{[]Rule{{Host: "example.org"}, {Host: "203.0.113.0/24", Direct: true}}, false},
		{[]Rule{{Host: "203.0.113.0/24", Direct: true}, {Host: "example.org"}}, true},
		{[]Rule{{Host: "203.0.113.7"}, {Host: "example.org", Direct: true}}, false},
	} {
		p := NewWithLibrary(Config{Rules: entry.rules}, nil)
		if got := p.DirectResolved("WWW.EXAMPLE.ORG.", "203.0.113.7"); got != entry.want {
			t.Errorf("%v: %v", entry.rules, got)
		}
		if p.DirectResolved("", "203.0.113.7") {
			t.Error("ambiguous domain bypassed proxy")
		}
	}
}
