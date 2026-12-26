package main

import (
	"os"
	"path/filepath"
	"testing"

	"fastcat.local/platform/sdk/client"
)

func TestOperatorCredentials(t *testing.T) {
	p := filepath.Join(t.TempDir(), "input")
	const password = " sample with spaces "
	if err := os.WriteFile(p, []byte(password+"\r\n"), 0600); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	got, err := operatorPassword(file)
	if err != nil || string(got) != password {
		t.Fatal("pipe format")
	}
	if err = file.Chmod(0644); err != nil {
		t.Fatal(err)
	}
	if _, err := operatorPassword(file); err == nil {
		t.Fatal("accepted a shared file")
	}
	if _, _, err := operator(t.Context(), client.Client{Token: "unused-bootstrap"}, "ops@example.invalid", nil); err == nil {
		t.Fatal("silently used a bootstrap token")
	}
	if _, _, err := operator(t.Context(), client.Client{}, "", nil); err == nil {
		t.Fatal("credentials required")
	}
}
