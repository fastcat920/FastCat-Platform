package control_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func mockCloud(t *testing.T) string {
	t.Helper()
	requireCloudRuntime(t)
	bin, err := exec.LookPath("php")
	must(t, err)
	provider, err := filepath.Abs("../clouddesk/testdata/provider.php")
	must(t, err)
	name := filepath.Join(t.TempDir(), "php-test")
	flag := name + ".fail"
	must(t, os.WriteFile(name, []byte("#!/bin/sh\nif [ -e \""+flag+"\" ]; then export FCP_TEST_FAIL=1; fi\nexec \""+bin+"\" -d auto_prepend_file=\""+provider+"\" \"$@\"\n"), 0700))
	t.Setenv("FCP_CLOUD_PHP", name)
	return flag
}
