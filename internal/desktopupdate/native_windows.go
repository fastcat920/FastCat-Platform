package desktopupdate

import (
	"debug/buildinfo"
	"fastcat.local/platform/sdk/remote"
	"golang.org/x/sys/windows"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unsafe"
)

func executable() (string, string, error) {
	name, e := os.Executable()
	if e != nil || !strings.EqualFold(filepath.Base(name), "FastCat.exe") {
		return "", "", ErrPlatform
	}
	return name, name, nil
}
func allowedDirectory(dir string, need int64) error {
	s, e := os.Lstat(dir)
	if e != nil || !s.IsDir() || strings.HasPrefix(dir, `\\`) || windows.GetCurrentProcessToken().IsElevated() {
		return ErrPermission
	}
	d, e := windows.UTF16PtrFromString(dir)
	var bytes uint64
	if e != nil || windows.GetDiskFreeSpaceEx(d, &bytes, nil, nil) != nil || bytes < uint64(need)+96<<20 {
		return ErrStorage
	}
	return nil
}
func trusted(file string) error {
	path, err := windows.UTF16PtrFromString(file)
	if err != nil {
		return ErrInvalid
	}
	f := windows.WinTrustFileInfo{Size: uint32(unsafe.Sizeof(windows.WinTrustFileInfo{})), FilePath: path}
	data := windows.WinTrustData{Size: uint32(unsafe.Sizeof(windows.WinTrustData{})), UIChoice: windows.WTD_UI_NONE, RevocationChecks: windows.WTD_REVOKE_WHOLECHAIN, UnionChoice: windows.WTD_CHOICE_FILE, StateAction: windows.WTD_STATEACTION_VERIFY, FileOrCatalogOrBlobOrSgnrOrCert: unsafe.Pointer(&f)}
	err = windows.WinVerifyTrustEx(windows.InvalidHWND, &windows.WINTRUST_ACTION_GENERIC_VERIFY_V2, &data)
	data.StateAction = windows.WTD_STATEACTION_CLOSE
	_ = windows.WinVerifyTrustEx(windows.InvalidHWND, &windows.WINTRUST_ACTION_GENERIC_VERIFY_V2, &data)
	if err != nil {
		return ErrInvalid
	}
	return nil
}
func verifyBinary(file string, t remote.Target, u remote.Update) error {
	if e := trusted(file); e != nil {
		return e
	}
	if u.Artifact.Format == "msi" {
		return nil
	}
	info, e := buildinfo.ReadFile(file)
	if e != nil || info.Path != "fastcat.local/platform/apps/desktop" {
		return ErrInvalid
	}
	for _, v := range info.Settings {
		if v.Key == "GOARCH" && v.Value == map[string]string{"x64": "amd64", "arm64": "arm64"}[t.Arch] {
			return nil
		}
	}
	return ErrInvalid
}
func packagePath(path, format string) bool {
	if format != "msi" || !filepath.IsAbs(path) {
		return false
	}
	for _, base := range []string{os.Getenv("ProgramFiles"), os.Getenv("ProgramW6432"), filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs")} {
		if filepath.IsAbs(base) && strings.EqualFold(filepath.Join(base, "FastCat", "FastCat.exe"), path) {
			return true
		}
	}
	return false
}
func packageOwner(path, format string) bool { return packagePath(path, format) }
func installPackage(file, format string) error {
	if format != "msi" {
		return ErrPlatform
	}
	dir, e := windows.GetSystemDirectory()
	if e != nil {
		return ErrPlatform
	}
	return exec.Command(filepath.Join(dir, "msiexec.exe"), "/i", file, "/passive", "/norestart").Run()
}
func environment() []string { return os.Environ() }
