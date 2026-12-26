package api

import (
	"slices"
	"strconv"
)

// A zero value is absent on older panels. Do not invent a price for it.
func (l Line) RateLabel() string {
	if l.RateBP <= 0 {
		return ""
	}
	return strconv.FormatFloat(float64(l.RateBP)/10000, 'f', -1, 64) + "×"
}

// DisplayGroups resolves the one place where each line is listed. Lines retains
// all entitled members for existing group choices, including secondary links.
// An explicit main group wins over display order. Filter against Lines even for
// old snapshots that contain an unavailable member.
func (n Network) DisplayGroups() []Group {
	groups := n.SelectableGroups()
	owners := make(map[string]string, len(n.Lines))
	for _, l := range n.Lines {
		owners[l.ID] = ""
	}
	pinned := map[string]bool{}
	for i, g := range groups {
		explicit := make(map[string]bool, len(g.Primary))
		for _, id := range g.Primary {
			explicit[id] = true
		}
		groups[i].Lines = nil
		groups[i].Primary = nil
		for _, id := range g.Lines {
			owner, ok := owners[id]
			if !ok {
				continue
			}
			groups[i].Lines = append(groups[i].Lines, id)
			if owner == "" || explicit[id] && !pinned[id] {
				owners[id] = g.ID
				pinned[id] = explicit[id]
			}
		}
	}
	for i, g := range groups {
		for _, id := range g.Lines {
			if owners[id] == g.ID {
				groups[i].Primary = append(groups[i].Primary, id)
			}
		}
	}
	return slices.DeleteFunc(groups, func(g Group) bool { return len(g.Lines) == 0 })
}

// Redacted is safe for the local display cache. In particular it carries no
// physical address, alternate entrance, SNI, certificate or probe target.
func (n Network) Redacted() Network {
	view := Network{Unavailable: n.Unavailable, Version: n.Version, Groups: n.DisplayGroups(), Lines: make([]Line, len(n.Lines))}
	for i, l := range n.Lines {
		view.Lines[i] = Line{ID: l.ID, Name: l.Name, RateBP: l.RateBP}
	}
	return view
}

// PublicView is the shared wire representation for client overviews and the
// native UI. Keep the trust material and even empty transport keys out of it.
func (n Network) PublicView() map[string]any {
	type label struct {
		ID     string `json:"id"`
		Name   string `json:"name"`
		RateBP int64  `json:"rate_bp,omitempty"`
		Rate   string `json:"rate,omitempty"`
	}
	lines := make([]label, 0, len(n.Lines))
	for _, l := range n.Lines {
		lines = append(lines, label{l.ID, l.Name, l.RateBP, l.RateLabel()})
	}
	return map[string]any{"lines": lines, "groups": n.DisplayGroups(), "version": n.Version, "unavailable": n.Unavailable}
}
