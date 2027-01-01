package service

import (
	"context"
	"encoding/json"
	"errors"
	"fastcat.local/platform/network/internal/retrylog"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/network/policy"
)

func (h *Host) store(d api.Deployment) error {
	if e := os.MkdirAll(h.StateDir, 0700); e != nil {
		return e
	}
	f, e := os.CreateTemp(h.StateDir, ".good-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	e = json.NewEncoder(f).Encode(d)
	if e == nil {
		e = f.Sync()
	}
	if ce := f.Close(); e != nil || ce != nil {
		return errors.Join(e, ce)
	}
	return os.Rename(f.Name(), filepath.Join(h.StateDir, "active.json"))
}
func (h *Host) previous() (api.Deployment, error) {
	var d api.Deployment
	b, e := os.ReadFile(filepath.Join(h.StateDir, "active.json"))
	if errors.Is(e, os.ErrNotExist) {
		return d, nil
	}
	if e != nil || json.Unmarshal(b, &d) != nil || d.Agent != h.Remote.Agent || d.Revision < 1 {
		return d, ErrConfig
	}
	return d, nil
}

// Reconcile checks the desired revision and reports the actual state. Parent
// must remain alive for the lifetime of the deployment, not just one request.
func (s *Supervisor) Reconcile(parent context.Context) (api.Observation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	h := s.Host
	var o api.Observation
	cached := api.Deployment{}
	if s.current.alive() {
		cached = s.last
	}
	d, err := h.Remote.AgentConfig(parent, cached)
	if err != nil {
		if errors.Is(err, api.Error{Code: "unauthorized"}) {
			s.current.close()
			s.current = nil
		}
		return o, err
	}
	if d.Agent != h.Remote.Agent || d.Revision < 1 {
		return o, ErrConfig
	}
	if s.last.Revision == 0 {
		last, e := h.previous()
		if e != nil {
			return o, e
		}
		s.last = last
	}
	if d.Revision < s.last.Revision {
		return o, ErrConfig
	}
	o.Desired = d.Revision
	o.Reason = "config"
	start := time.Now()
	report := func() (api.Observation, error) {
		var active *[]string
		if s.current.alive() {
			o.Applied = s.last.Revision
			var sessions []api.EntrySessions
			if node := s.current.node; node != nil && (h.Port != 0 || d.DevicePresence) {
				var grants []string
				sessions, grants = node.Snapshot(d.DevicePresence)
				if d.DevicePresence {
					active = &grants
				}
			}
			if h.Port != 0 {
				st := &api.ServiceStats{}
				if o.Applied == o.Desired {
					st.Links = s.current.links
				}
				if h.Role == "exit" {
					st.Diagnostics = 1
					st.SharedLanding = true
				}
				if o.Healthy && h.Role != "outlet" {
					st.ProbeMS = max(1, time.Since(start).Milliseconds())
				}
				if f := s.current.front; f != nil {
					c := f.Stats()
					st.Active = c.Active
					st.Failed = c.Failed
					st.Dropped = c.Dropped
				}
				if s.current.node != nil {
					st.Sessions = &sessions
					for _, b := range sessions {
						st.Active += b.Active
					}
				}
				o.Stats = st
			}
		}
		return o, h.Remote.Do(parent, "POST", "/v1/agent/status", api.AgentReport{Observation: o, ActiveGrants: active}, nil)
	}
	if s.current.alive() && s.last.Revision == d.Revision {
		if err := h.probe(parent, s.current); err == nil {
			o.Healthy = true
			o.Reason = "ok"
		} else if errors.Is(err, policy.ErrOutlet) {
			o.Reason = "upstream"
		} else {
			o.Reason = "probe"
		}
		return report()
	}
	if s.failed == d.Revision && s.current.alive() {
		o.Reason = "rollback"
		return report()
	}
	spec, e := Parse(d.Spec)
	if e != nil || spec.Role != h.Role {
		return report()
	}
	if h.Port != 0 {
		addr, err := netip.ParseAddrPort(spec.Listen)
		if err != nil || int(addr.Port()) != h.Port {
			return report()
		}
	}
	if _, e = h.policies(nil, spec); e != nil {
		return report()
	}
	old := s.last
	if s.current.alive() && reflect.DeepEqual(s.current.spec, spec) {
		if e = s.check(parent, s.current); e != nil {
			o.Reason = "probe"
			return report()
		}
		if e = h.store(d); e != nil {
			o.Reason = "state"
			return report()
		}
		s.last = d
		s.failed = 0
		o.Healthy = true
		o.Reason = "ok"
		return report()
	}
	// A failed rollout must not destroy active NAT mappings. Test a replacement
	// on its new socket first. A same-port forwarder is staged on loopback.
	keep := s.current.alive() && s.current.spec.Listen != spec.Listen && spec.Role != "exit"
	if !keep && s.current.alive() && spec.Role == "front" {
		shadow := spec
		shadow.Listen = "127.0.0.1:0"
		trial, err := h.start(parent, shadow)
		if err == nil {
			err = s.check(parent, trial)
			trial.close()
		}
		if err != nil {
			s.failed = d.Revision
			o.Reason = "rollback"
			return report()
		}
	}
	if !keep && s.current.alive() && spec.Role == "exit" && s.current.spec.Listen != spec.Listen {
		sock, err := net.ListenPacket("udp", spec.Listen)
		if err != nil {
			s.failed = d.Revision
			o.Reason = "rollback"
			return report()
		}
		sock.Close()
	}
	if !keep {
		s.current.close()
		s.current = nil
	}
	next, e := h.start(parent, spec)
	if e != nil {
		o.Reason = "listen"
	} else if e = s.check(parent, next); e != nil {
		if h.Port != 0 && len(next.links) > 0 {
			o.Stats = &api.ServiceStats{Links: next.links}
		}
		o.Reason = "probe"
		if errors.Is(e, policy.ErrOutlet) {
			o.Reason = "upstream"
		}
	} else if e = h.store(d); e != nil {
		o.Reason = "state"
	}
	if e == nil {
		s.current.close()
		s.current = next
		s.last = d
		s.failed = 0
		o.Reason = "ok"
		o.Healthy = true
		return report()
	}
	next.close()
	if keep && s.current.alive() {
		s.failed = d.Revision
		o.Reason = "rollback"
		return report()
	}
	if old.Revision > 0 && old.Revision < d.Revision && parent.Err() == nil {
		if prev, e := Parse(old.Spec); e == nil {
			if back, e := h.start(parent, prev); e == nil {
				if s.check(parent, back) == nil {
					s.current = back
					s.failed = d.Revision
					o.Reason = "rollback"
				} else {
					back.close()
				}
			}
		}
	}
	return report()
}
func (s *Supervisor) Run(ctx context.Context) error {
	defer s.Close()
	failures := retrylog.New("deployment sync failed")
	defer failures.Flush()
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		_, err := s.Reconcile(ctx)
		if ctx.Err() == nil && (!errors.Is(err, api.Error{Code: "unauthorized"}) || s.Host.Port == 0) {
			failures.Observe(err)
		} else {
			failures.Flush()
		}
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
	}
}
