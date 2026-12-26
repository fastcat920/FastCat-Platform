package desktopupdate

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Exercise the host's real read-only metadata parser without installing a package.
func TestDebianPackageIdentity(t *testing.T) {
	if !exists("/usr/bin/dpkg-deb") {
		t.Skip("requires Debian tools")
	}
	for _, name := range []string{"fastcat", "unrelated"} {
		root := t.TempDir()
		control := filepath.Join(root, "DEBIAN")
		if e := os.Mkdir(control, 0755); e != nil {
			t.Fatal(e)
		}
		meta := "Package: " + name + "\nVersion: 0.0.1\nArchitecture: arm64\nMaintainer: Test <test@example.invalid>\nDescription: isolated fixture\n"
		if e := os.WriteFile(filepath.Join(control, "control"), []byte(meta), 0644); e != nil {
			t.Fatal(e)
		}
		pkg := filepath.Join(t.TempDir(), "test.deb")
		if b, e := exec.Command("/usr/bin/dpkg-deb", "--build", root, pkg).CombinedOutput(); e != nil {
			t.Fatal(e, string(b))
		}
		if packageIdentity(t.Context(), pkg, "deb", "arm64") != (name == "fastcat") || packageIdentity(t.Context(), pkg, "deb", "x64") || packageIdentity(t.Context(), pkg, "deb", "universal") {
			t.Fatal("package identity", name)
		}
	}
	if packageOwner("/tmp/fastcat", "deb") || packageOwner("/usr/bin/bash", "rpm") {
		t.Fatal("non-managed target")
	}
}
