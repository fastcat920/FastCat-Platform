package desktopupdate

import (
	"context"
	"encoding/binary"
	"fastcat.local/platform/sdk/remote"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

func executable() (string, string, error) {
	exe, e := os.Executable()
	app, root := os.Getenv("APPIMAGE"), os.Getenv("APPDIR")
	if e != nil || !filepath.IsAbs(root) || !filepath.IsAbs(app) || !filePattern.MatchString(filepath.Base(app)) ||
		!strings.HasPrefix(exe, filepath.Clean(root)+"/") || filepath.Base(exe) != "FastCat" {
		return "", "", ErrPlatform
	}
	if f, e := os.Lstat(app); e != nil || !f.Mode().IsRegular() || f.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return "", "", ErrPermission
	}
	if !appImage(app, remote.Host("linux", "0.0.0", 1).Arch) {
		return "", "", ErrPlatform
	}
	return app, exe, nil
}
func allowedDirectory(path string, need int64) error {
	st, e := os.Lstat(path)
	if e != nil || !st.IsDir() || st.Mode().Perm()&0022 != 0 || st.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) || os.Geteuid() == 0 {
		return ErrPermission
	}
	var fs syscall.Statfs_t
	if syscall.Statfs(path, &fs) != nil || int64(fs.Bavail)*int64(fs.Bsize) < need+96<<20 {
		return ErrStorage
	}
	return nil
}
func appImage(path, arch string) bool {
	f, e := regular(path)
	if e != nil {
		return false
	}
	defer f.Close()
	var b [20]byte
	if n, e := f.Read(b[:]); e != nil || n != len(b) || string(b[:6]) != "\x7fELF\x02\x01" || string(b[8:11]) != "AI\x02" {
		return false
	}
	return binary.LittleEndian.Uint16(b[18:]) == map[string]uint16{"x64": 62, "arm64": 183}[arch]
}

// Query package metadata without invoking a shell or any package hooks.
func packageField(ctx context.Context, tool string, args ...string) string {
	cmd := exec.CommandContext(ctx, tool, args...)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C"}
	data, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}
func packageIdentity(ctx context.Context, file, format, arch string) bool {
	switch format {
	case "deb":
		want := map[string]string{"x64": "amd64", "arm64": "arm64"}[arch]
		return want != "" && packageField(ctx, "/usr/bin/dpkg-deb", "-f", file, "Package") == "fastcat" &&
			packageField(ctx, "/usr/bin/dpkg-deb", "-f", file, "Architecture") == want
	case "rpm":
		want := map[string]string{"x64": "x86_64", "arm64": "aarch64"}[arch]
		return want != "" && packageField(ctx, "/usr/bin/rpm", "-qp", "--qf", "%{NAME} %{ARCH}", file) == "fastcat "+want
	}
	return false
}
func packageOwner(file, format string) bool {
	if !packagePath(file, format) {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if format == "rpm" {
		return packageField(ctx, "/usr/bin/rpm", "-qf", "--qf", "%{NAME}", file) == "fastcat"
	}
	got := packageField(ctx, "/usr/bin/dpkg-query", "-S", file)
	owner, name, _ := strings.Cut(got, ": ")
	return name == file && (owner == "fastcat" || owner == "fastcat:arm64" || owner == "fastcat:amd64")
}
func verifyBinary(file string, t remote.Target, u remote.Update) error {
	if SystemPackage(u) {
		if !exists("/usr/bin/pkcon") {
			return ErrPlatform
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if !packageIdentity(ctx, file, u.Artifact.Format, t.Arch) {
			return ErrInvalid
		}
		return nil
	}
	if !appImage(file, t.Arch) {
		return ErrInvalid
	}
	return nil
}
func packagePath(name, format string) bool {
	return (name == "/usr/bin/fastcat" || name == "/opt/fastcat/FastCat") && exists("/usr/bin/pkcon") &&
		(format == "deb" && exists("/usr/bin/dpkg-deb") && exists("/usr/bin/dpkg-query") || format == "rpm" && exists("/usr/bin/rpm"))
}
func installPackage(file, format string) error {
	if format != "deb" && format != "rpm" {
		return ErrPlatform
	}
	// PackageKit may require a polkit confirmation. Never allow untrusted packages.
	return exec.Command("/usr/bin/pkcon", "-y", "install-local", file).Run()
}
func environment() []string {
	out := []string{}
	for _, v := range os.Environ() {
		name, _, _ := strings.Cut(v, "=")
		switch name {
		case "APPIMAGE", "APPDIR", "ARGV0", "OWD", "LD_LIBRARY_PATH", "LD_PRELOAD", "APPIMAGE_SILENT_INSTALL":
			continue
		}
		out = append(out, v)
	}
	return out
}
