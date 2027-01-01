package exit

import "time"

func (n *Node) Available() bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.failed == nil && !n.updated.IsZero() && time.Since(n.updated) < n.MaxStale
}
