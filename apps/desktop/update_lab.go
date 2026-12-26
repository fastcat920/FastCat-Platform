//go:build fcplab

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Drive actual controls across replacement of the signed AppImage. The
// receipt, reauthentication and new QUIC connection must all be present.
func driveUpdate(w *window) error {
	root := os.Getenv("FCP_NATIVE_FIXTURE")
	if w.current.err {
		return fmt.Errorf("update step %d failed on %s: %s", w.step, w.current.section, w.current.notice)
	}
	if time.Since(w.since) > 32*time.Second {
		return fmt.Errorf("update step %d timed out on %s", w.step, w.current.section)
	}
	if time.Since(w.since) < 350*time.Millisecond {
		return nil
	}
	text := w.current.notice
	for _, row := range w.current.rows {
		text += " " + row.text
	}
	if fixture.mode == "upgraded" {
		if w.current.section != "home" || !strings.Contains(text, "127.0.0.1:") {
			return nil
		}
		if e := os.WriteFile(filepath.Join(root, "reconnected"), []byte("ok"), 0600); e != nil {
			return e
		}
		fmt.Println("PASS Linux installation, restart, authenticated session and restored QUIC proxy")
		fixture.mode = ""
		w.ui.quit()
		return nil
	}
	actions := []string{"update-later", "signin", "connect", "profile", "check", "download-install"}
	if w.step >= len(actions) {
		return nil
	}
	pages := []string{"update", "login", "home", "home", "profile", "update"}
	if pages[w.step] != w.current.section {
		return nil
	}
	var data map[string]string
	if actions[w.step] == "signin" {
		raw, e := os.ReadFile(filepath.Join(root, "test.json"))
		if e != nil {
			return e
		}
		var credentials struct{ Email, Password string }
		if json.Unmarshal(raw, &credentials) != nil {
			return errors.New("expected isolated account")
		}
		data = map[string]string{"email": credentials.Email, "password": credentials.Password}
	}
	if w.step == 3 && !strings.Contains(text, "127.0.0.1:") {
		return errors.New("not connected at install")
	}
	if !w.ui.activate(actions[w.step], data) {
		return fmt.Errorf("control %s missing", actions[w.step])
	}
	fmt.Println("PASS Linux control", actions[w.step])
	w.step++
	w.since = time.Now()
	return nil
}
