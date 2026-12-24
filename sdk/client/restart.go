package client

// RestartSelection snapshots the user's actual selection, not the currently
// favored entry or a possibly newer edit in the UI. Never persist addresses.
func (c *Connection) RestartSelection() (string, string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.valid() != nil || len(c.links) == 0 || !c.links[0].live() || c.links[0].renew.IsZero() {
		return "", "", false
	}
	return c.Line, c.Group, true
}
