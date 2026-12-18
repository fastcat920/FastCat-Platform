package service

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/maintenance"
)

// Only the unprivileged host Agent writes the command handoff. The root
// worker re-verifies signature, machine identity, sequence, action and TTL.
func (m *Machine) receipt() *api.AgentReceipt {
	if m.MaintenanceDir == "" {
		return nil
	}
	path := filepath.Join(m.MaintenanceDir, "maintenance.json")
	info, e := os.Stat(path)
	if e != nil || !info.Mode().IsRegular() || info.Size() > 4096 || time.Since(info.ModTime()) > 45*time.Second {
		return nil
	}
	b, e := os.ReadFile(path)
	var r api.AgentReceipt
	if e != nil || json.Unmarshal(b, &r) != nil || !maintenance.ValidReceipt(r) {
		return nil
	}
	return &r
}
func (m *Machine) handoff(cmd *api.AgentCommand, receipt *api.AgentReceipt) error {
	if m.MaintenanceDir == "" {
		return nil
	}
	path := filepath.Join(m.Host.StateDir, "command.json")
	if cmd == nil {
		if e := os.Remove(path); e != nil && !errors.Is(e, os.ErrNotExist) {
			return e
		}
		return nil
	}
	if receipt == nil || !maintenance.Verify(api.CommandPin{Host: m.Host.Remote.Agent, Key: m.Host.Public}, *cmd, receipt.Seq, time.Now()) {
		return ErrConfig
	}
	f, e := os.CreateTemp(m.Host.StateDir, ".command-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	e = json.NewEncoder(f).Encode(cmd)
	if e == nil {
		e = f.Sync()
	}
	if err := f.Close(); err != nil || e != nil {
		return errors.Join(e, err)
	}
	return os.Rename(f.Name(), path)
}
