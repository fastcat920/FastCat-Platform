//go:build linux && !android

package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

func loginItem(enable *bool) (bool, error) {
	dir, e := os.UserConfigDir()
	if e != nil {
		return false, e
	}
	dir = filepath.Join(dir, "autostart")
	file := filepath.Join(dir, "fastcat-platform.desktop")
	data, e := os.ReadFile(file)
	exists := e == nil
	if e != nil && !errors.Is(e, os.ErrNotExist) {
		return false, e
	}
	if exists && !strings.Contains(string(data), "\nX-FastCat-Managed=true\n") {
		return false, errVault
	}
	if enable == nil || *enable == exists {
		return exists, nil
	}
	if !*enable {
		return false, os.Remove(file)
	}
	path, e := os.Executable()
	if e != nil {
		return false, e
	}
	if strings.ContainsAny(path, "\n\r") {
		return false, errVault
	}
	path = strings.NewReplacer("\\", "\\\\\\\\", "%", "%%", "$", "\\\\$", "`", "\\\\`", "\"", "\\\\\"").Replace(path)
	entry := "[Desktop Entry]\nType=Application\nName=FastCat\nX-FastCat-Managed=true\nExec=\"" + path + "\"\n"
	if e = os.MkdirAll(dir, 0700); e != nil {
		return false, e
	}
	return true, atomicFile(file, []byte(entry))
}
