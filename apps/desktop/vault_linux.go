//go:build linux && !android

package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"os/exec"
	"time"
)

type keyring struct{}

func platformVault(string) vault { return keyring{} }
func ring(action string, input []byte) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	args := []string{action}
	if action == "store" {
		args = append(args, "--label=FastCat native device")
	}
	args = append(args, "service", "com.fastcat.platform.native", "item", "identity-v1")
	cmd := exec.CommandContext(ctx, "secret-tool", args...)
	cmd.Stdin = bytes.NewReader(input)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, e := cmd.Output()
	if action == "lookup" && ctx.Err() == nil && e != nil && cmd.ProcessState != nil && cmd.ProcessState.ExitCode() == 1 && stderr.Len() == 0 {
		return nil, nil
	}
	return out, e
}
func (keyring) Load() (secrets, error) {
	raw, e := ring("lookup", nil)
	if e != nil || len(raw) == 0 {
		return secrets{}, e
	}
	b, e := base64.StdEncoding.DecodeString(string(bytes.TrimSpace(raw)))
	if e != nil {
		return secrets{}, errVault
	}
	var item secrets
	e = json.Unmarshal(b, &item)
	if len(item.Device) != 32 {
		return secrets{}, errVault
	}
	return item, e
}
func (keyring) Save(item secrets) error {
	raw, _ := json.Marshal(item)
	_, e := ring("store", []byte(base64.StdEncoding.EncodeToString(raw)))
	return e
}
