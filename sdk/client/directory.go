package client

import "fastcat.local/platform/api"

// Directory is the same presentation model on every native host. Primary
// contains the individual buttons in this section, Lines contains the IDs
// eligible for its automatic choice (including older secondary links).
// The final unnamed section only contains individual buttons.
type Directory struct {
	Sections   []api.Group
	ManualOnly bool
}

func autoExclusions(groups []api.Group, group string) (map[string]bool, bool) {
	var excluded map[string]bool
	for _, g := range groups {
		if !g.ManualOnly {
			continue
		}
		if group != "" && g.ID == group {
			return nil, true
		}
		if excluded == nil {
			excluded = make(map[string]bool)
		}
		for _, id := range g.Primary {
			excluded[id] = true
		}
	}
	return excluded, false
}

func RouteDirectory(n api.Network) Directory {
	groups := n.DisplayGroups()
	excluded, _ := autoExclusions(groups, "")
	d := Directory{ManualOnly: len(n.Lines) > 0 && len(excluded) == len(n.Lines)}
	placed := make(map[string]bool, len(n.Lines))
	for _, g := range groups {
		for _, id := range g.Primary {
			placed[id] = true
		}
		ids := g.Lines
		g.Lines = nil
		if !g.ManualOnly {
			for _, id := range ids {
				if !excluded[id] {
					g.Lines = append(g.Lines, id)
				}
			}
		}
		if len(g.Primary)+len(g.Lines) > 0 {
			d.Sections = append(d.Sections, g)
		}
	}
	var rest api.Group
	for _, l := range n.Lines {
		if !placed[l.ID] {
			rest.Primary = append(rest.Primary, l.ID)
		}
	}
	if len(rest.Primary) > 0 {
		d.Sections = append(d.Sections, rest)
	}
	return d
}
