package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLanguageSwitch(t *testing.T) {
	defer useEnglish.Store(false)
	a := &app{dir: t.TempDir(), page: "login", selected: "fast", group: ""}
	for _, code := range []string{"en", "zh", "system"} {
		p, err := a.handle(event{action: "set-language:" + code, fields: map[string]string{"password": "not-saved"}})
		if err != nil || !p.relabel || a.selected != "fast" || a.page != "login" {
			t.Fatal("form reset", err)
		}
		if code == "en" && p.title != "Sign in to FastCat" || code == "zh" && p.title != "登录 FastCat" {
			t.Fatal("language", p.title)
		}
		bytes, err := os.ReadFile(filepath.Join(a.dir, "language"))
		if err != nil || string(bytes) != code {
			t.Fatal("preference", err)
		}
	}
	if a.language("bad") == nil {
		t.Fatal("bad code")
	}
}
