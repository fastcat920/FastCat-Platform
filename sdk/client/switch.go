package client

import (
	"context"
	"fastcat.local/platform/api"
)

// SelectionError tests a preference against a freshly authorized snapshot.
// No candidates in an explicit group never means unrestricted selection.
func SelectionError(n api.Network, line, group string) error {
	if line != "" && group != "" {
		return api.Error{Code: "invalid_input"}
	}
	if len(n.Lines) == 0 && n.Unavailable != "" {
		return api.Error{Code: n.Unavailable}
	}
	for _, l := range choiceMembers(n, line, group) {
		if line == "" || line == l.ID {
			return nil
		}
	}
	if group != "" {
		return api.Error{Code: "group_empty"}
	}
	if line == "" && len(n.Lines) > 0 {
		return api.Error{Code: "manual_only"}
	}
	return ErrUnavailable
}

// Explicit selections can reach every entitled line. Auto selection never
// crosses a manual-only main group, even via a secondary legacy membership.
func choiceMembers(n api.Network, line, group string) []api.Line {
	if line != "" {
		return n.Lines
	}
	excluded, manual := autoExclusions(n.DisplayGroups(), group)
	if manual {
		return nil
	}
	lines := Members(n, group)
	if len(excluded) == 0 {
		return lines
	}
	out := make([]api.Line, 0, len(lines))
	for _, l := range lines {
		if !excluded[l.ID] {
			out = append(out, l)
		}
	}
	return out
}

// Caller holds mu. Switching tears down existing streams; grant renewal may
// instead let its original streams drain.
func (c *Connection) dropLinks() {
	for _, l := range c.links {
		l.stop()
		l.Close()
	}
	for _, l := range c.draining {
		l.Close()
	}
	c.links = nil
	c.draining = nil
}

// Switch uses a preflight read supplied by the terminal. The OS packet
// interface and proxy listener survive. Connect obtains a new authoritative
// network + device grant and can never fall back to the previous preference.
func (c *Connection) Switch(ctx context.Context, n api.Network, line, group string) (api.Line, error) {
	if err := SelectionError(n, line, group); err != nil {
		return api.Line{}, err
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return api.Line{}, errClosed
	}
	if err := ctx.Err(); err != nil {
		c.mu.Unlock()
		return api.Line{}, err
	}
	if c.Line == line && c.Group == group {
		c.mu.Unlock()
		return c.Connect(ctx)
	}
	c.generation++
	if c.cancelRefresh != nil {
		c.cancelRefresh()
	}
	if c.cancelGrowth != nil {
		c.cancelGrowth()
	}
	c.dropLinks()
	c.repair.clear()
	c.Line, c.Group = line, group
	c.snapshot = networkSnapshot{}
	c.wake()
	c.repair.signal()
	c.mu.Unlock()
	return c.Connect(ctx)
}

// DiagnosticLine samples one candidate within the user's selection,
// excluding manual-only groups from automatic diagnosis.
func DiagnosticLine(n api.Network, line, group string) (api.Line, int) {
	if SelectionError(n, line, group) != nil {
		return api.Line{}, -1
	}
	for _, candidate := range choiceMembers(n, line, group) {
		if line != "" && line != candidate.ID {
			continue
		}
		for i, l := range n.Lines {
			if l.ID == candidate.ID {
				return l, i
			}
		}
	}
	return api.Line{}, -1
}
