package client

import (
	"testing"

	"fastcat.local/platform/api"
)

func TestAssistanceLine(t *testing.T) {
	n := api.Network{Lines: []api.Line{{ID: "manual"}, {ID: "allowed"}}, Groups: []api.Group{{ID: "m", Lines: []string{"manual"}, Primary: []string{"manual"}, ManualOnly: true}}}
	for _, tc := range []struct {
		line, group string
		want        int
	}{{"", "", 1}, {"manual", "", 0}, {"", "invalid", -1}, {"missing", "", -1}, {"", "m", -1}} {
		_, pos := DiagnosticLine(n, tc.line, tc.group)
		if pos != tc.want {
			t.Errorf("line %q group %q: %d", tc.line, tc.group, pos)
		}
	}
}
