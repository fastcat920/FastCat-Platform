package desktopupdate

import (
	"bufio"
	"fastcat.local/platform/sdk/remote"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Arm is a two-phase handoff. The child does no replacement until the UI
// has persisted the session, closed the tunnel, and explicitly committed.
type Handoff struct {
	input io.WriteCloser
	child *exec.Cmd
}

func (p *Pending) Arm() (*Handoff, error) {
	cmd := exec.Command(filepath.Join(p.dir, p.helper()), Helper)
	cmd.Env = environment()
	cmd.Dir = p.dir
	in, e := cmd.StdinPipe()
	if e != nil {
		return nil, ErrLaunch
	}
	out, e := cmd.StdoutPipe()
	if e != nil {
		in.Close()
		return nil, ErrLaunch
	}
	if cmd.Start() != nil {
		in.Close()
		out.Close()
		return nil, ErrLaunch
	}
	h := &Handoff{in, cmd}
	result := make(chan string, 1)
	go func() { s, _ := bufio.NewReader(out).ReadString('\n'); result <- s }()
	select {
	case s := <-result:
		if s == "ready\n" {
			return h, nil
		}
	case <-time.After(90 * time.Second):
	}
	h.Abort()
	return nil, ErrLaunch
}
func (h *Handoff) Abort() {
	if h != nil {
		h.input.Close()
		done := make(chan struct{})
		go func() { _ = h.child.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			_ = h.child.Process.Kill()
			<-done
		}
	}
}
func (h *Handoff) Commit() {
	if h == nil {
		return
	}
	_, _ = fmt.Fprintln(h.input, "install")
	h.input.Close()
	_ = h.child.Process.Release()
}

func RunHelper(t remote.Target) error {
	helper, e := os.Executable()
	if e != nil {
		return ErrLaunch
	}
	dir := filepath.Dir(helper)
	var m manifest
	if readJSON(filepath.Join(dir, "manifest.json"), &m) != nil || !m.validate(t, remote.DesktopKey) ||
		filepath.Base(helper) != m.helper() || filepath.Base(dir) != ".fastcat-update-"+m.ID {
		return ErrInvalid
	}
	current := filepath.Join(filepath.Dir(dir), m.Name)
	if m.Origin != "" {
		current = m.Origin
	}
	if allowedDirectory(filepath.Dir(dir), 0) != nil {
		return ErrPermission
	}
	lock := filepath.Join(filepath.Dir(dir), ".fastcat-update.lock")
	if e = acquire(lock, m.ID); e != nil {
		return e
	}
	defer os.Remove(lock)
	p := &Pending{m, dir}
	if e = p.check(current); e != nil {
		return e
	}
	if _, e = fmt.Fprintln(os.Stdout, "ready"); e != nil {
		return ErrLaunch
	}
	ready := make(chan bool, 1)
	go func() {
		s, e := bufio.NewReader(io.LimitReader(os.Stdin, 10)).ReadString('\n')
		ready <- e == nil && s == "install\n"
	}()
	select {
	case ok := <-ready:
		if !ok {
			return ErrLaunch
		}
	case <-time.After(90 * time.Second):
		return ErrLaunch
	}
	if SystemPackage(p.Update) {
		return p.applySystem(current, launch)
	}
	return p.apply(current, launch)
}

// Let the OS own elevated writes and the rollback of its package database.
// Only a verified FastCat package for the existing package-managed binary
// may use this path. Never replace a managed executable ourselves.
func (p *Pending) applySystem(current string, run launcher) error {
	if e := p.check(current); e != nil {
		return e
	}
	payload := filepath.Join(p.dir, p.filename())
	if installPackage(payload, p.Update.Artifact.Format) != nil {
		if sum, _ := digest(current); sum == p.Prior {
			run(current, reverted+p.ID, "")
		}
		return ErrLaunch
	}
	if sum, e := digest(current); e != nil || sum == p.Prior {
		run(current, reverted+p.ID, "")
		return ErrLaunch
	}
	if !run(current, receipt+p.ID, filepath.Join(p.dir, "healthy")) {
		return ErrLaunch
	}
	return nil
}
func acquire(path, id string) error {
	if st, e := os.Lstat(path); e == nil && st.Mode().IsRegular() && time.Since(st.ModTime()) > 30*time.Minute {
		if data, e := os.ReadFile(path); e == nil && txPattern.Match(data) {
			_ = os.Remove(path)
		}
	}
	l, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return ErrBusy
	}
	_, e = l.WriteString(id)
	if l.Close() != nil || e != nil {
		_ = os.Remove(path)
		return ErrStorage
	}
	return nil
}

func (p *Pending) check(current string) error {
	if SystemPackage(p.Update) && !packageOwner(current, p.Update.Artifact.Format) {
		return ErrPlatform
	}
	for name, sum := range map[string]string{current: p.Prior, filepath.Join(p.dir, "previous"): p.Prior, filepath.Join(p.dir, p.filename()): p.Update.Artifact.SHA256} {
		if actual, err := digest(name); err != nil || actual != sum {
			return ErrInvalid
		}
	}
	return verifyBinary(filepath.Join(p.dir, p.filename()), p.Old, p.Update)
}
func swap(src, target string) error {
	limit := time.Now().Add(15 * time.Second)
	for {
		if e := os.Rename(src, target); e == nil {
			return nil
		}
		if time.Now().After(limit) {
			return ErrPermission
		}
		time.Sleep(180 * time.Millisecond)
	}
}

type launcher func(string, string, string) bool

func (p *Pending) apply(current string, run launcher) error {
	next := filepath.Join(p.dir, p.filename())
	if sum, e := digest(current); e != nil || sum != p.Prior {
		return ErrInvalid
	}
	if sum, e := digest(next); e != nil || sum != p.Update.Artifact.SHA256 {
		return ErrInvalid
	}
	if e := writeJSON(filepath.Join(filepath.Dir(current), journalName), activation{ID: p.ID}); e != nil {
		run(current, reverted+p.ID, "")
		return e
	}
	if e := swap(next, current); e != nil {
		run(current, reverted+p.ID, "")
		return e
	}
	if run(current, receipt+p.ID, filepath.Join(p.dir, "healthy")) {
		return nil
	}
	if e := p.revert(current, run); e != nil {
		return e
	}
	return ErrLaunch
}
func launch(path, arg, checkpoint string) bool {
	cmd := exec.Command(path, arg)
	cmd.Env = environment()
	cmd.Dir = filepath.Dir(path)
	if cmd.Start() != nil {
		return false
	}
	if checkpoint == "" {
		_ = cmd.Process.Release()
		return true
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	start := time.Now()
	timer := time.NewTicker(300 * time.Millisecond)
	defer timer.Stop()
	for {
		select {
		case err := <-done:
			return err == nil && healthy(checkpoint)
		case <-timer.C:
			if time.Since(start) >= 8*time.Second && healthy(checkpoint) {
				return true
			}
			if time.Since(start) > 90*time.Second {
				_ = cmd.Process.Kill()
				<-done
				return false
			}
		}
	}
}
func exists(path string) bool { _, e := os.Stat(path); return e == nil }
func healthy(path string) bool {
	if b, e := os.ReadFile(path); e == nil {
		return string(b) == filepath.Base(filepath.Dir(path))
	}
	return false
}

// A receipt never accepts a filesystem path from the command line.
type Receipt struct {
	ID       string
	Rollback bool
	From, To int64
	dir      string
}

func ReadReceipt(t remote.Target, args []string) *Receipt {
	if len(args) != 1 {
		return nil
	}
	key, ok := strings.CutPrefix(args[0], receipt)
	rollback := !ok
	if rollback {
		key, ok = strings.CutPrefix(args[0], reverted)
	}
	if !ok || !txPattern.MatchString(key) {
		return nil
	}
	current, _, e := executable()
	var dir string
	if e == nil {
		dir = jobDir(current, key)
	}
	var installed bool
	if e != nil || !exists(filepath.Join(dir, "manifest.json")) {
		base, e := os.UserConfigDir()
		if e != nil {
			return nil
		}
		current, e = os.Executable()
		if e != nil {
			return nil
		}
		dir = filepath.Join(base, "FastCat", "native", "updates", ".fastcat-update-"+key)
		installed = true
	}
	var m manifest
	if readJSON(filepath.Join(dir, "manifest.json"), &m) != nil || m.ID != key || !m.validate(m.Old, remote.DesktopKey) || filepath.Base(current) != m.Name || installed != SystemPackage(m.Update) || installed && m.Origin != current {
		return nil
	}
	expected := remote.Host(m.Old.Platform, m.Update.Version, m.Update.Build)
	if rollback {
		expected = m.Old
	}
	if t != expected {
		return nil
	}
	return &Receipt{ID: key, Rollback: rollback, From: m.Old.Build, To: m.Update.Build, dir: dir}
}
func (r *Receipt) Healthy() {
	if r == nil || r.Rollback {
		return
	}
	_ = os.WriteFile(filepath.Join(r.dir, "healthy"), []byte(filepath.Base(r.dir)), 0600)
}
