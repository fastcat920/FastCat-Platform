package client

import (
	"errors"
	"fastcat.local/platform/api"
	"slices"
	"testing"
)

func TestMainGroupAutoBoundaries(t *testing.T) {
	n := api.Network{Lines: []api.Line{{ID: "a", Name: "A", RateBP: 25000}, {ID: "b"}, {ID: "c"}}, Groups: []api.Group{
		{ID: "first", Lines: []string{"a", "b", "private"}},
		{ID: "second", Lines: []string{"a"}, Primary: []string{"a"}, ManualOnly: true},
		{ID: "c", Lines: []string{"c"}},
	}}
	view := n.Redacted()
	if len(view.Groups) != 2 || !slices.Equal(view.Groups[0].Primary, []string{"b"}) || len(view.Groups[0].Lines) != 2 || view.Lines[0].RateBP != 25000 {
		t.Fatalf("wrong directory %+v", view)
	}
	d := RouteDirectory(n)
	if len(d.Sections) != 3 || d.ManualOnly || !slices.Equal(d.Sections[0].Lines, []string{"b"}) ||
		!slices.Equal(d.Sections[1].Primary, []string{"a"}) || len(d.Sections[1].Lines) != 0 ||
		d.Sections[2].ID != "" || !slices.Equal(d.Sections[2].Primary, []string{"c"}) || view.Lines[0].RateLabel() != "2.5×" {
		t.Fatalf("wrong rendered groups %+v", d)
	}
	if len(n.Groups[0].Lines) != 3 || n.Groups[0].Primary != nil {
		t.Fatal("mutated source")
	}
	for _, tc := range []struct{ line, group, ids string }{{"", "", "bc"}, {"", "first", "b"}, {"a", "", "a"}, {"", "second", ""}, {"", "missing", ""}, {"", "c", "c"}} {
		for _, snapshot := range []api.Network{n, view} {
			got := ""
			for _, l := range candidates(snapshot, tc.line, tc.group, api.Line{}) {
				got += l.ID
			}
			if got != tc.ids || (SelectionError(snapshot, tc.line, tc.group) == nil) != (got != "") {
				t.Fatalf("%+v got %s", tc, got)
			}
		}
	}
	n.Lines = n.Lines[:1]
	if d := RouteDirectory(n); !d.ManualOnly || len(d.Sections) != 1 || d.Sections[0].ID != "second" {
		t.Fatalf("displayed an empty group or auto choice %+v", d)
	}
	if !errors.Is(SelectionError(n, "", ""), api.Error{Code: "manual_only"}) {
		t.Fatal("did not request explicit choice")
	}
}
