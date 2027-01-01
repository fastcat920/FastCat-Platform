package control

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"os"
	"testing"
	"time"
)

func TestDriveBackup(t *testing.T) {
	s := Server{Key: ed25519.NewKeyFromSeed(make([]byte, 32))}
	blob := s.driveBox().Seal(nil, nil, []byte("secret"), nil)
	if bytes.Contains(blob, []byte("secret")) {
		t.Fatal("plaintext")
	}
	blob[13] ^= 1
	if _, e := s.driveBox().Open(nil, nil, blob, nil); e == nil {
		t.Fatal("invalid token")
	}
	dir := t.TempDir()
	t.Setenv("FCP_BACKUP_DIR", dir)
	t.Setenv("FCP_BACKUP_REMOTES", "archive")
	t.Setenv("FCP_RCLONE_CONFIG", dir+"/config")
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	ctx := context.Background()
	if _, _, e := s.remote(ctx, "remote:../invalid"); e == nil {
		t.Fatal("invalid remote")
	}
	if e := os.WriteFile(dir+"/rclone", []byte(`#!/bin/sh
set -e
case "$7" in
copyto) cp "$8" "$RCLONE_CONFIG.data";;
cat) cat "$RCLONE_CONFIG.data";;
deletefile) rm "$RCLONE_CONFIG.data";;
*) exit 1;;
esac
`), 0700); e != nil {
		t.Fatal(e)
	}
	os.WriteFile(vaultPath("probe"), []byte("encrypted"), 0600)
	sum, _, _ := digestFile(vaultPath("probe"))
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	if e := s.vaultTransfer(ctx, "remote:archive", "probe", sum, false); e != nil {
		t.Fatal(e)
	}
	if e := s.vaultTransfer(ctx, "remote:archive", "probe", sum, true); e != nil {
		t.Fatal(e)
	}
}
