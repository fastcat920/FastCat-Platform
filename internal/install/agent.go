// Package install handles staged, signed Agent updates on a dedicated host.
// The install directory must only be writable by the installing administrator.
package install

import (
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"

	"fastcat.local/platform/internal/release"
)

type Installer struct {
	Dir string
	Key ed25519.PublicKey
	// Restart must verify the service using the new binary before returning.
	Restart func() error
}
type State struct {
	Active, Previous release.Manifest
	Highest          int64
}

var ErrRollback = errors.New("failed health check, restored previous release")

func (i Installer) path(m release.Manifest) string { return filepath.Join(i.Dir, "releases", m.SHA) }
func (i Installer) validate(m release.Manifest) error {
	if m.Component != "agent" || m.OS != runtime.GOOS || m.Arch != runtime.GOARCH {
		return release.ErrInvalid
	}
	return m.Verify(i.Key)
}
func (i Installer) check(m release.Manifest) error {
	if e := i.validate(m); e != nil {
		return e
	}
	info, e := os.Lstat(i.path(m))
	if e != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
		return release.ErrInvalid
	}
	f, e := os.Open(i.path(m))
	if e != nil {
		return e
	}
	defer f.Close()
	return m.Check(f)
}
func (i Installer) Status() (State, error) {
	var state State
	b, e := os.ReadFile(filepath.Join(i.Dir, "state.json"))
	if errors.Is(e, os.ErrNotExist) {
		return state, nil
	}
	if e != nil || json.Unmarshal(b, &state) != nil || state.Highest < state.Active.Build {
		return state, release.ErrInvalid
	}
	// Verify the path systemd actually starts as well as the signed file.
	// An interrupted swap must never report the old manifest as active.
	link, err := os.Readlink(filepath.Join(i.Dir, "agent"))
	if err != nil || link != filepath.Join("releases", state.Active.SHA) {
		return state, release.ErrInvalid
	}
	if e := i.check(state.Active); e != nil {
		return state, e
	}
	return state, nil
}
func (i Installer) lock() (func(), error) {
	if i.Dir == "" || i.Restart == nil || len(i.Key) != ed25519.PublicKeySize {
		return nil, release.ErrInvalid
	}
	if e := os.MkdirAll(filepath.Join(i.Dir, "releases"), 0755); e != nil {
		return nil, e
	}
	path := filepath.Join(i.Dir, ".installing")
	if e := os.Mkdir(path, 0700); e != nil {
		return nil, fmt.Errorf("cannot acquire install lock: %w", e)
	}
	return func() { _ = os.Remove(path) }, nil
}
func (i Installer) Apply(m release.Manifest, payload io.Reader) error {
	if e := i.validate(m); e != nil {
		return e
	}
	unlock, e := i.lock()
	if e != nil {
		return e
	}
	defer unlock()
	state, e := i.Status()
	if e != nil {
		return e
	}
	if m.Build <= state.Highest {
		return errors.New("non-increasing build number")
	}
	staging, e := os.CreateTemp(filepath.Join(i.Dir, "releases"), "artifact-")
	if e != nil {
		return e
	}
	defer os.Remove(staging.Name())
	defer staging.Close()
	if n, e := io.Copy(staging, io.LimitReader(payload, m.Size+1)); e != nil || n != m.Size {
		return release.ErrInvalid
	}
	if _, e = staging.Seek(0, io.SeekStart); e != nil {
		return e
	}
	if e = m.Check(staging); e != nil {
		return e
	}
	if e = staging.Chmod(0755); e != nil {
		return e
	}
	if e = staging.Sync(); e != nil {
		return e
	}
	if e = staging.Close(); e != nil {
		return e
	}
	if e = os.Rename(staging.Name(), i.path(m)); e != nil {
		return e
	}
	return i.activate(state, State{Active: m, Previous: state.Active, Highest: m.Build})
}
func (i Installer) Rollback() error {
	unlock, e := i.lock()
	if e != nil {
		return e
	}
	defer unlock()
	state, e := i.Status()
	if e != nil {
		return e
	}
	if e = i.check(state.Previous); e != nil {
		return errors.New("no verified previous release")
	}
	return i.activate(state, State{Active: state.Previous, Previous: state.Active, Highest: state.Highest})
}
func (i Installer) link(m release.Manifest) error {
	active := filepath.Join(i.Dir, "agent")
	if m.Build == 0 {
		return os.Remove(active)
	}
	if e := i.check(m); e != nil {
		return e
	}
	tmp := filepath.Join(i.Dir, ".installing", "next")
	if e := os.Symlink(filepath.Join("releases", m.SHA), tmp); e != nil {
		return e
	}
	defer os.Remove(tmp)
	return os.Rename(tmp, active)
}
func (i Installer) activate(old, next State) error {
	if e := i.link(next.Active); e != nil {
		return e
	}
	e := i.Restart()
	if e == nil {
		tmp := filepath.Join(i.Dir, ".installing", "state.json")
		defer os.Remove(tmp)
		b, err := json.Marshal(next)
		if err != nil {
			return err
		}
		e = os.WriteFile(tmp, b, 0600)
		if e == nil {
			e = os.Rename(tmp, filepath.Join(i.Dir, "state.json"))
		}
	}
	if e == nil {
		return nil
	}
	if back := i.link(old.Active); back != nil {
		return errors.Join(e, fmt.Errorf("failed to restore symlink: %w", back))
	}
	if old.Active.Build == 0 {
		return fmt.Errorf("initial deployment failed: %w", e)
	}
	if back := i.Restart(); back != nil {
		return errors.Join(e, fmt.Errorf("failed to restore healthy service: %w", back))
	}
	return errors.Join(ErrRollback, e)
}
