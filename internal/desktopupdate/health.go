package desktopupdate

import (
	"fastcat.local/platform/sdk/remote"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const Recover = "--fastcat-restore-previous"
const journalName = ".fastcat-activation.json"

// The journal is written before the atomic replacement. A new build can
// identify the activation after a power cut without accepting a command
// line filename. Normal exits close this guard, including offline starts.
type activation struct {
	ID      string
	Started int64
	Running bool
	Count   int
}

func (a *activation) begin(now int64) bool {
	if a.Running && a.Started <= now && now-a.Started <= 90 {
		a.Count++
	} else {
		a.Count = 0
	}
	a.Started = now
	a.Running = true
	return a.Count >= 3
}

type Guard struct {
	file string
	a    activation
}

func (g *Guard) Clean() {
	if g == nil {
		return
	}
	var a activation
	if readJSON(g.file, &a) == nil && a == g.a {
		a.Running = false
		a.Count = 0
		_ = writeJSON(g.file, a)
	}
}
func activated(t remote.Target, current string) (*Pending, *Guard) {
	path := filepath.Join(filepath.Dir(current), journalName)
	var a activation
	if readJSON(path, &a) != nil || !txPattern.MatchString(a.ID) {
		return nil, nil
	}
	dir := jobDir(current, a.ID)
	var m manifest
	if readJSON(filepath.Join(dir, "manifest.json"), &m) != nil || m.ID != a.ID ||
		!Portable(m.Update) || !m.validate(m.Old, remote.DesktopKey) || m.Name != filepath.Base(current) ||
		t.Platform != m.Old.Platform || t.Arch != m.Old.Arch || t.Version != m.Update.Version || t.Build != m.Update.Build {
		return nil, nil
	}
	if actual, e := digest(current); e != nil || actual != m.Update.Artifact.SHA256 {
		return nil, nil
	}
	return &Pending{m, dir}, &Guard{path, a}
}

// The installer watches the first launch. This second guard catches an
// early crash loop on the following launches, within the same 15 minutes.
func Begin(t remote.Target, r *Receipt) (*Guard, *Receipt, bool) {
	current, exe, e := executable()
	if e != nil || r != nil && r.Rollback {
		return nil, r, false
	}
	prune(filepath.Dir(current))
	p, g := activated(t, current)
	if p == nil {
		return nil, r, false
	}
	failed := g.a.begin(time.Now().Unix())
	if writeJSON(g.file, g.a) != nil {
		return nil, r, false
	}
	if failed {
		// Only run a fresh copy of ourselves, not a binary selected by the journal.
		worker := filepath.Join(p.dir, "FastCatRecovery")
		if t.Platform == "windows" {
			worker += ".exe"
		}
		if _, e := duplicate(exe, worker); e == nil {
			cmd := exec.Command(worker, Recover)
			cmd.Dir = p.dir
			cmd.Env = environment()
			if cmd.Start() == nil {
				_ = cmd.Process.Release()
				return nil, nil, true
			}
		}
	}
	if r == nil && g.a.Count == 0 && !healthy(filepath.Join(p.dir, "healthy")) {
		r = &Receipt{ID: p.ID, From: p.Old.Build, To: p.Update.Build, dir: p.dir}
	}
	return g, r, false
}
func RunRecovery(t remote.Target) error {
	exe, e := os.Executable()
	if e != nil {
		return ErrInvalid
	}
	dir := filepath.Dir(exe)
	var m manifest
	if readJSON(filepath.Join(dir, "manifest.json"), &m) != nil || !m.validPath() || !Portable(m.Update) {
		return ErrInvalid
	}
	current := filepath.Join(filepath.Dir(dir), m.Name)
	p, g := activated(t, current)
	if p == nil || p.dir != dir || g.a.Count < 3 || allowedDirectory(filepath.Dir(current), 0) != nil {
		return ErrInvalid
	}
	lock := filepath.Join(filepath.Dir(dir), ".fastcat-update.lock")
	if e = acquire(lock, p.ID); e != nil {
		return e
	}
	defer os.Remove(lock)
	return p.revert(current, launch)
}
func (p *Pending) revert(current string, run launcher) error {
	backup := filepath.Join(p.dir, "previous")
	if sum, e := digest(backup); e != nil || sum != p.Prior {
		return ErrInvalid
	}
	if sum, e := digest(current); e != nil || sum != p.Update.Artifact.SHA256 {
		return ErrInvalid
	}
	if e := swap(backup, current); e != nil {
		return e
	}
	_ = os.Remove(filepath.Join(filepath.Dir(current), journalName))
	if !run(current, reverted+p.ID, "") {
		return ErrLaunch
	}
	return nil
}

// Only remove files owned by a recognized, expired transaction. Do not
// recursively delete or follow links in directories supplied by others.
func prune(root string) {
	contents, e := os.ReadDir(root)
	if e != nil {
		return
	}
	for _, entry := range contents {
		key, ok := strings.CutPrefix(entry.Name(), ".fastcat-update-")
		if !ok || !entry.IsDir() || !txPattern.MatchString(key) {
			continue
		}
		dir := filepath.Join(root, entry.Name())
		var m manifest
		if readJSON(filepath.Join(dir, "manifest.json"), &m) != nil || m.ID != key || !m.validPath() || !remote.InstallFormat(m.Old.Platform, m.Update.Artifact.Format, m.Update.Artifact.Arch) || time.Since(time.Unix(m.Created, 0)) < 7*24*time.Hour {
			continue
		}
		for _, name := range []string{"previous", m.filename(), m.helper(), "healthy", "FastCatRecovery", "FastCatRecovery.exe", "manifest.json"} {
			file := filepath.Join(dir, name)
			if st, e := os.Lstat(file); e == nil && st.Mode().IsRegular() {
				_ = os.Remove(file)
			}
		}
		_ = os.Remove(dir)
	}
}
