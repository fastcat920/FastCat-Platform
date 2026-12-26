// Package probe is bound into the phase-one acceptance apps only.
package probe

import (
	"context"
	"errors"
	"time"

	"fastcat.local/platform/internal/lab"
)

// DeviceKey signs with a platform-managed P-256 key, returning DER bytes.
// The caller returns nil on signing failure. Secrets never enter the Go API.
type DeviceKey interface {
	PublicDER() []byte
	SignMessage(message []byte) []byte
}
type signer struct{ key DeviceKey }

func (s signer) PublicKey() ([]byte, error) {
	b := s.key.PublicDER()
	if len(b) == 0 {
		return nil, errors.New("device public key unavailable")
	}
	return b, nil
}
func (s signer) Sign(message []byte) ([]byte, error) {
	b := s.key.SignMessage(message)
	if len(b) == 0 {
		return nil, errors.New("OS signing failed")
	}
	return b, nil
}
func Run(config string, key DeviceKey) string {
	if key == nil {
		return "FAIL missing signer"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var cfg lab.Config
	mode := "LAN"
	if config == "" {
		p, e := lab.New("127.0.0.1:0", time.Minute)
		if e != nil {
			return "FAIL " + e.Error()
		}
		cfg = p.Config
		mode = "loopback"
		done := make(chan struct{})
		go func() { defer close(done); _ = p.Serve(ctx, nil) }()
		defer func() { cancel(); <-done }()
	} else {
		var e error
		cfg, e = lab.Decode(config)
		if e != nil {
			return "FAIL invalid lab config"
		}
	}
	result, e := lab.Check(ctx, cfg, signer{key})
	if e != nil {
		return "FAIL " + mode + " " + e.Error()
	}
	return result + " mode=" + mode
}
