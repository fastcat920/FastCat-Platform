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

// Both Windows language tags and POSIX locale names can include a
// territory, script or encoding. Only an actual Chinese language tag selects Chinese.
func systemEnglish(locale string) bool {
	lang := strings.TrimSpace(locale)
	if i := strings.IndexAny(lang, "-_.@"); i >= 0 {
		lang = lang[:i]
	}
	return !strings.EqualFold(lang, "zh")
}

func localized(original, translation string) string {
	if useEnglish.Load() && strings.TrimSpace(translation) != "" {
		return translation
	}
	return original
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
	useEnglish.Store(mode == "en" || mode == "system" && systemEnglish(userLocale()))
	a.locale = mode
	return nil
}
