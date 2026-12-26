// Package desktopupdate handles signed, per-user releases of the Windows and
// Linux clients. Neither the catalog nor a URL can select a command or a path.
package desktopupdate

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"fastcat.local/platform/internal/staging"
	"fastcat.local/platform/sdk/remote"
)

var (
	ErrPermission = errors.New("update_permission")
	ErrInvalid    = errors.New("update_untrusted")
	ErrStorage    = errors.New("update_storage")
	ErrPlatform   = errors.New("update_manual")
	ErrBusy       = errors.New("update_busy")
	ErrLaunch     = errors.New("update_launch")
	txPattern     = regexp.MustCompile("^[a-f0-9]{32}$")
	filePattern   = regexp.MustCompile("(?i)^FastCat([._-][a-zA-Z0-9._-]{1,80})?\\.AppImage$")
)

const Helper = "--fastcat-install"
const receipt = "--fastcat-updated="
const reverted = "--fastcat-reverted="

type manifest struct {
	Origin  string
	ID      string
	Name    string
	Prior   string
	Old     remote.Target
	Update  remote.Update
	Created int64
}

func (m manifest) helper() string {
	if m.Old.Platform == "windows" {
		return "FastCatApply.exe"
	}
	return "FastCatApply"
}
func (m manifest) filename() string { return "FastCat." + m.Update.Artifact.Format }
func (m manifest) validate(t remote.Target, public string) bool {
	return Supported(m.Update) && t == m.Old && txPattern.MatchString(m.ID) && len(m.Prior) == 64 && m.validPath() &&
		m.Update.InstallationStatus(public, t, remote.SystemVersion()) == "verified" && time.Since(time.Unix(m.Created, 0)) < 15*time.Minute && time.Since(time.Unix(m.Created, 0)) >= -time.Minute
}
func (m manifest) validPath() bool {
	if SystemPackage(m.Update) {
		return filepath.Base(m.Origin) == m.Name && packagePath(m.Origin, m.Update.Artifact.Format)
	}
	return m.Origin == "" && allowedName(m.Name, m.Old.Platform)
}
func SystemPackage(u remote.Update) bool {
	return u.Installation == "verified" && (u.Artifact.Format == "msi" || u.Artifact.Format == "deb" || u.Artifact.Format == "rpm")
}
func Supported(u remote.Update) bool { return Portable(u) || SystemPackage(u) }

// A standalone binary must not be converted into a system package (or
// vice versa) by simply changing a download link in the panel.
func Available(u remote.Update) bool {
	if SystemPackage(u) {
		exe, e := os.Executable()
		return e == nil && packageOwner(exe, u.Artifact.Format)
	}
	if !Portable(u) {
		return false
	}
	path, _, e := executable()
	return e == nil && allowedDirectory(filepath.Dir(path), u.Artifact.Size) == nil
}
func allowedName(name, platform string) bool {
	return platform == "windows" && strings.EqualFold(name, "FastCat.exe") || platform == "linux" && filePattern.MatchString(name)
}
func Portable(u remote.Update) bool {
	return u.Installation == "verified" && (u.Artifact.Format == "appimage" || u.Artifact.Format == "exe")
}
func id() string { var b [16]byte; _, _ = rand.Read(b[:]); return hex.EncodeToString(b[:]) }
func regular(name string) (*os.File, error) {
	st, e := os.Lstat(name)
	if e != nil || !st.Mode().IsRegular() || st.Size() < 1 || st.Size() > 8<<30 {
		return nil, ErrInvalid
	}
	f, e := os.Open(name)
	if e != nil {
		return nil, ErrInvalid
	}
	if info, e := f.Stat(); e != nil || !os.SameFile(st, info) {
		f.Close()
		return nil, ErrInvalid
	}
	return f, nil
}
func digest(path string) (string, error) {
	f, e := regular(path)
	if e != nil {
		return "", e
	}
	defer f.Close()
	return hash(f, io.Discard)
}
func hash(f *os.File, w io.Writer) (string, error) {
	h := sha256.New()
	n, e := io.Copy(io.MultiWriter(w, h), io.LimitReader(f, 8<<30+1))
	if e != nil || n > 8<<30 {
		return "", ErrStorage
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
func duplicate(src, dst string) (string, error) {
	f, e := regular(src)
	if e != nil {
		return "", e
	}
	defer f.Close()
	out, e := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
	if e != nil {
		return "", ErrStorage
	}
	sum, e := hash(f, out)
	if e == nil {
		e = out.Sync()
	}
	if out.Close() != nil || e != nil {
		return "", ErrStorage
	}
	return sum, nil
}
func writeJSON(filename string, data any) error {
	tmp, e := os.CreateTemp(filepath.Dir(filename), ".save-*")
	if e != nil {
		return ErrStorage
	}
	defer os.Remove(tmp.Name())
	e = json.NewEncoder(tmp).Encode(data)
	if e == nil {
		e = tmp.Sync()
	}
	if tmp.Close() != nil || e != nil || os.Rename(tmp.Name(), filename) != nil {
		return ErrStorage
	}
	return nil
}
func readJSON(filename string, v any) error {
	f, e := regular(filename)
	if e != nil {
		return e
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, 64<<10+1))
	if e != nil || len(b) > 64<<10 || json.Unmarshal(b, v) != nil {
		return ErrInvalid
	}
	return nil
}
func jobDir(path, id string) string { return filepath.Join(filepath.Dir(path), ".fastcat-update-"+id) }

type Pending struct {
	manifest
	dir string
}

func (p *Pending) Cancel() {
	if p != nil && p.dir != "" {
		_ = os.RemoveAll(p.dir)
		p.dir = ""
	}
}
func buildJob(t remote.Target, u remote.Update, current, exe, source string) (*Pending, error) {
	old, err := os.Lstat(current)
	if err != nil || !old.Mode().IsRegular() || !filepath.IsAbs(current) {
		return nil, ErrPlatform
	}
	m := manifest{ID: id(), Name: filepath.Base(current), Old: t, Update: u, Created: time.Now().Unix()}
	parent := filepath.Dir(current)
	if SystemPackage(u) {
		m.Origin = current
		parent = filepath.Dir(source)
	}
	if !m.validPath() || SystemPackage(u) && !packageOwner(current, u.Artifact.Format) {
		return nil, ErrPlatform
	}
	if err = allowedDirectory(parent, old.Size()+u.Artifact.Size); err != nil {
		return nil, err
	}
	if SystemPackage(u) {
		prune(parent)
	}
	dir := filepath.Join(parent, ".fastcat-update-"+m.ID)
	if os.Mkdir(dir, 0700) != nil {
		return nil, ErrPermission
	}
	ok := false
	defer func() {
		if !ok {
			_ = os.RemoveAll(dir)
		}
	}()
	dst := filepath.Join(dir, m.filename())
	sum, e := duplicate(source, dst)
	if e != nil {
		return nil, e
	}
	if s, err := os.Stat(dst); err != nil || s.Size() != u.Artifact.Size || sum != u.Artifact.SHA256 {
		return nil, ErrInvalid
	}
	if e = verifyBinary(dst, t, u); e != nil {
		return nil, e
	}
	if m.Prior, e = duplicate(current, filepath.Join(dir, "previous")); e != nil {
		return nil, e
	}
	if _, e = duplicate(exe, filepath.Join(dir, m.helper())); e != nil {
		return nil, e
	}
	if e = writeJSON(filepath.Join(dir, "manifest.json"), m); e != nil {
		return nil, e
	}
	ok = true
	return &Pending{manifest: m, dir: dir}, nil
}
func Prepare(ctx context.Context, t remote.Target, u remote.Update, dir string) (*Pending, error) {
	if t.Platform != runtime.GOOS || t != remote.Host(t.Platform, t.Version, t.Build) || u.InstallationStatus(remote.DesktopKey, t, remote.SystemVersion()) != "verified" {
		return nil, ErrInvalid
	}
	if !Supported(u) {
		return nil, ErrPlatform
	}
	current, exe, e := executable()
	if SystemPackage(u) {
		current, e = os.Executable()
		exe = current
	}
	if e != nil {
		return nil, e
	}
	name, e := staging.Name(u)
	if e != nil || !filepath.IsAbs(dir) {
		return nil, ErrInvalid
	}
	if ctx.Err() != nil {
		return nil, ErrLaunch
	}
	return buildJob(t, u, current, exe, filepath.Join(dir, name))
}
