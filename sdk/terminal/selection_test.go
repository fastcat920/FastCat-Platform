package terminal

import (
	"fastcat.local/platform/api"
	"testing"
)

func TestPreferenceFollowsEntitlements(t *testing.T) {
	n := api.Network{Lines: []api.Line{{ID: "a", Name: "香港"}, {ID: "b", Name: "新加坡"}}, Groups: []api.Group{{ID: "group", Name: "狮城", Lines: []string{"b"}}}}
	for _, s := range []saved{{PreferredLine: "a"}, {PreferredLine: "missing"}, {PreferredGroup: "group"}, {PreferredGroup: "missing"}, {}} {
		want := s
		s.reconcile(n)
		if s.PreferredGroup == "group" && s.PreferredName != "狮城" {
			t.Fatal("group label")
		}
		s.reconcile(api.Network{})
		if s.PreferredGroup != want.PreferredGroup || s.PreferredLine != want.PreferredLine {
			t.Errorf("temporary availability changed preference %+v", s)
		}
	}
	s := saved{PreferredGroup: "group"}
	s.reconcile(n)
	n.Groups[0].Name = "SG"
	s.reconcile(n)
	if s.PreferredName != "SG" || s.PreferredLine != "" || s.PreferredGroup != "group" {
		t.Fatal("rename changed preference")
	}
	s.reconcile(api.Network{Lines: n.Lines[:1]})
	if s.PreferredGroup != "group" || s.PreferredName != "SG" {
		t.Fatal("missing group")
	}
}
