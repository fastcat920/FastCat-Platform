package service

import (
	"context"
	"errors"
	"fastcat.local/platform/network/internal/retrylog"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"fastcat.local/platform/api"
)

var serviceName = regexp.MustCompile("^[a-z0-9][a-z0-9-]{0,47}$")

// Machine reconciles a set of independent supervisors. A failed service never
// blocks an unrelated listener or shares its key, rollback file or usage spool.
type Machine struct {
	MaintenanceDir string
	Host           *Host
	mu             sync.Mutex
	children       map[string]*child
	sampler        Sampler
	replay         time.Time
}
type child struct {
	cancel    context.CancelFunc
	done      chan struct{}
	slot      api.ServiceSlot
	version   int
	listening atomic.Bool
}

func (m *Machine) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.stop(nil)
}
func (m *Machine) stop(keep map[string]api.ServiceSlot) {
	for id, c := range m.children {
		if keep[id] != c.slot {
			c.cancel()
		}
	}
	for id, c := range m.children {
		if keep[id] != c.slot {
			<-c.done
			delete(m.children, id)
		}
	}
}
func (m *Machine) Sync(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	h := m.Host
	if h == nil || h.Role != "host" || h.StateDir == "" {
		return ErrConfig
	}
	info := m.sampler.Sample()
	info.ForwardStatus = map[string]int{}
	for id, c := range m.children {
		if c.version > 0 {
			v := c.version
			if !c.listening.Load() {
				v = -v
			}
			info.ForwardStatus[id] = v
		}
	}
	info.Receipt = m.receipt()
	var state api.MachineLease
	if e := h.Remote.Do(ctx, "POST", "/v1/agent/heartbeat", info, &state); e != nil {
		if errors.Is(e, api.Error{Code: "unauthorized"}) {
			m.stop(nil)
		}
		return e
	}
	taskError := m.handoff(state.Command, info.Receipt)
	want := map[string]api.ServiceSlot{}
	if state.Enabled {
		for _, slot := range state.Services {
			if !serviceName.MatchString(slot.ID) || slot.Port < 1024 || slot.Port > 65535 || want[slot.ID].ID != "" {
				return ErrConfig
			}
			switch slot.Role {
			case "front", "exit":
				if slot.Transport != "udp" {
					return ErrConfig
				}
			case "tunnel", "outlet":
				if slot.Transport != "tcp" {
					return ErrConfig
				}
			default:
				return ErrConfig
			}
			want[slot.ID] = slot
		}
	}
	rules := map[string]api.ForwardRule{}
	for _, r := range state.Forwards {
		if !state.Enabled || !r.Enabled || !serviceName.MatchString(r.ID) || want[r.ID].ID != "" || r.Port < 1024 || r.Port > 65535 || r.Protocol != "tcp" && r.Protocol != "udp" {
			continue
		}
		conflict := false
		for _, slot := range want {
			if slot.Transport == r.Protocol && slot.Port == r.Port {
				conflict = true
				break
			}
		}
		if conflict {
			continue
		}
		rules[r.ID] = r
		want[r.ID] = api.ServiceSlot{ID: r.ID, Role: "forward", Transport: r.Protocol, Port: r.Port}
	}
	if err := writeListeners(h.StateDir, want); err != nil {
		return err
	}
	if m.children == nil {
		m.children = map[string]*child{}
	}
	for id, r := range rules {
		if c := m.children[id]; c != nil && c.version != r.Version {
			c.cancel()
			<-c.done
			delete(m.children, id)
		}
	}
	m.stop(want)
	for id, slot := range want {
		if c := m.children[id]; c != nil {
			select {
			case <-c.done:
				c.cancel()
				delete(m.children, id)
			default:
				continue
			}
		}
		session, cancel := context.WithCancel(ctx)
		c := &child{cancel: cancel, done: make(chan struct{}), slot: slot}
		rule := rules[id]
		c.version = rule.Version
		m.children[id] = c
		go func() {
			defer close(c.done)
			if slot.Role == "forward" {
				defer c.listening.Store(false)
				serveForward(session, rule, &c.listening)
				return
			}
			if e := m.runService(session, slot); e != nil && session.Err() == nil {
				log.Printf("service %s sync failed (%T)", slot.ID, e)
			}
		}()
	}
	m.replayRetired(ctx, want)
	return taskError
}
func (m *Machine) runService(ctx context.Context, slot api.ServiceSlot) error {
	h := m.Host
	dir := filepath.Join(h.StateDir, "services", slot.ID)
	for ctx.Err() == nil {
		c, e := Load(dir)
		if e != nil && !errors.Is(e, os.ErrNotExist) {
			if _, err := os.Stat(filepath.Join(dir, "identity.json")); !errors.Is(err, os.ErrNotExist) {
				return e
			}
		}
		if e != nil {
			if e = bindIdentity(ctx, h.Remote, dir, "", slot.ID); e != nil {
				return e
			}
			if c, e = Load(dir); e != nil {
				return e
			}
		}
		if c.Host.ID != slot.ID || c.Host.Role != slot.Role || c.Base != h.Remote.Base {
			return ErrConfig
		}
		sub, e := c.ready(ctx, dir, h.Remote.HTTP)
		if e != nil {
			return e
		}
		sub.PermitLocal = h.PermitLocal
		sub.Poll = h.Poll
		sub.Port = slot.Port
		stopAt := time.Until(sub.Cert.Leaf.NotAfter.Add(-7 * 24 * time.Hour))
		if stopAt <= 0 {
			if e = c.Renew(ctx, dir, h.Remote.HTTP); e == nil {
				continue
			}
			stopAt = min(time.Hour, time.Until(sub.Cert.Leaf.NotAfter))
		}
		session, cancel := context.WithTimeout(ctx, stopAt)
		e = (&Supervisor{Host: sub}).Run(session)
		cancel()
		if e != nil {
			return e
		}
	}
	return nil
}

func (m *Machine) Run(ctx context.Context) error {
	defer m.Close()
	failures := retrylog.New("machine sync failed")
	defer failures.Flush()
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		if err := m.Sync(ctx); ctx.Err() == nil {
			failures.Observe(err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

// Publish only transport and port. The local helper checks the actual process
// owning each socket before adding a firewall rule.
func writeListeners(dir string, want map[string]api.ServiceSlot) error {
	lines := make([]string, 0, len(want))
	for _, s := range want {
		lines = append(lines, fmt.Sprintf("%d/%s", s.Port, s.Transport))
	}
	slices.Sort(lines)
	body := strings.Join(lines, "\n") + "\n"
	file := filepath.Join(dir, "listeners")
	if b, err := os.ReadFile(file); err == nil && string(b) == body {
		return nil
	}
	f, err := os.CreateTemp(dir, ".listeners-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(body)
	if e := f.Close(); err != nil || e != nil {
		return errors.Join(err, e)
	}
	return os.Rename(f.Name(), file)
}
