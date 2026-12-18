package service

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/network/exit"
	"fastcat.local/platform/sdk/client"
)

// An interrupted final settlement must be replayed even if the service is no
// longer in the machine lease. The panel deduplicates by agent and batch ID.
// Use only this host's authenticated panel and the original exit identity.
func (m *Machine) replayRetired(ctx context.Context, keep map[string]api.ServiceSlot) {
	if time.Since(m.replay) < time.Minute {
		return
	}
	m.replay = time.Now()
	base := filepath.Join(m.Host.StateDir, "services")
	dirs, err := os.ReadDir(base)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	for _, d := range dirs {
		if ctx.Err() != nil {
			return
		}
		if !d.IsDir() || !serviceName.MatchString(d.Name()) || keep[d.Name()].ID != "" {
			continue
		}
		dir := filepath.Join(base, d.Name())
		path := filepath.Join(dir, "usage")
		if files, err := os.ReadDir(path); err != nil || len(files) == 0 {
			continue
		}
		c, err := Load(dir)
		if err != nil || c.Base != m.Host.Remote.Base || c.Host.ID != d.Name() || c.Host.Role != "exit" {
			continue
		}
		ledger := exit.Ledger{Dir: path, Remote: client.Client{HTTP: m.Host.Remote.HTTP, Base: m.Host.Remote.Base, Agent: c.Host.ID, Token: c.Host.Secret}}
		if err := ledger.Flush(ctx); err != nil {
			continue
		}
	}
}
