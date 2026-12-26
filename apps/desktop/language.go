package main

import (
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"

	"fastcat.local/platform/design"
)

var english = design.English()
var useEnglish atomic.Bool

func tr(label string) string {
	if useEnglish.Load() {
		if s, ok := english[label]; ok {
			return s
		}
	}
	return label
}

func (a *app) language(mode string) error {
	file := filepath.Join(a.dir, "language")
	if mode == "" {
		if data, err := os.ReadFile(file); err == nil && len(data) < 12 {
			mode = string(data)
		}
	} else {
		if mode != "zh" && mode != "en" && mode != "system" {
			return errVault
		}
		if err := atomicFile(file, []byte(mode)); err != nil {
			return err
		}
	}
	if mode != "zh" && mode != "en" {
		mode = "system"
	}
	useEnglish.Store(mode == "en" || mode == "system" && strings.HasPrefix(strings.ToLower(userLocale()), "en"))
	a.locale = mode
	return nil
}
