package main

import (
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fastcat.local/platform/internal/release"
	"flag"
	"io"
	"os"
	"strings"
)

// Sign offline. Read the seed from a protected input stream, never an argument.
func sign(args []string) error {
	f := flag.NewFlagSet("sign", flag.ContinueOnError)
	var m release.Metadata
	f.StringVar(&m.Component, "component", "", "component name")
	f.StringVar(&m.Version, "version", "", "semantic version")
	f.Int64Var(&m.Build, "build", 0, "monotonic build number")
	f.StringVar(&m.OS, "os", "", "target system")
	f.StringVar(&m.Arch, "arch", "", "target architecture")
	file := f.String("file", "", "artifact path")
	pub := f.String("export-public", "", "new public key file (optional)")
	if e := f.Parse(args); e != nil {
		return e
	}
	b, e := io.ReadAll(io.LimitReader(os.Stdin, 1024))
	if e != nil {
		return e
	}
	seed, e := hex.DecodeString(strings.TrimSpace(string(b)))
	if e != nil || len(seed) != ed25519.SeedSize {
		return errors.New("expected a private release seed in hex on stdin")
	}
	k := ed25519.NewKeyFromSeed(seed)
	artifact, e := os.Open(*file)
	if e != nil {
		return e
	}
	defer artifact.Close()
	manifest, e := release.Sign(k, m, artifact)
	if e != nil {
		return e
	}
	if *pub != "" {
		out, e := os.OpenFile(*pub, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
		if e != nil {
			return e
		}
		_, e = out.WriteString(hex.EncodeToString(k.Public().(ed25519.PublicKey)) + "\n")
		if ce := out.Close(); e != nil || ce != nil {
			return errors.Join(e, ce)
		}
	}
	return json.NewEncoder(os.Stdout).Encode(manifest)
}
