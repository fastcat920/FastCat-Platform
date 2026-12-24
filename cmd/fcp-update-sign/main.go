// Command fcp-update-sign runs on the build machine, never the control plane.
// It emits a small detached proof next to the already platform-signed asset.
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"fastcat.local/platform/sdk/remote"
)

func main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
func run(args []string, input io.Reader, output io.Writer) error {
	set := flag.NewFlagSet("fcp-update-sign", flag.ContinueOnError)
	printPublic := set.Bool("public", false, "print the public key for the 32-byte seed on stdin")
	newKey := set.String("generate", "", "create a new 0600 private seed file and print the public key")
	file := set.String("file", "", "final signed artifact path")
	platform := set.String("platform", "", "windows, linux or macos")
	version := set.String("version", "", "client version")
	build := set.Int64("build", 0, "monotonic build")
	arch := set.String("arch", "", "x64, arm64 or universal")
	format := set.String("format", "", "exe, msi, appimage, deb, rpm or dmg")
	var p remote.DesktopProof
	set.StringVar(&p.Sparkle, "sparkle", "", "Sparkle archive edSignature (macOS only)")
	set.IntVar(&p.MinimumUpdater, "updater", remote.UpdaterABI, "minimum updater version")
	set.StringVar(&p.MinimumOS, "os", "", "minimum numeric system version")
	if err := set.Parse(args); err != nil {
		return err
	}
	if set.NArg() != 0 {
		return errors.New("unexpected argument")
	}
	if *newKey != "" {
		pub, priv, e := ed25519.GenerateKey(rand.Reader)
		if e != nil {
			return e
		}
		f, e := os.OpenFile(*newKey, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if e != nil {
			return e
		}
		_, e = fmt.Fprintln(f, base64.StdEncoding.EncodeToString(priv.Seed()))
		closeErr := f.Close()
		if e != nil {
			return e
		}
		if closeErr != nil {
			return closeErr
		}
		_, e = fmt.Fprintln(output, base64.StdEncoding.EncodeToString(pub))
		return e
	}
	if *file == "" && !*printPublic {
		return errors.New("missing -file")
	}
	raw, e := io.ReadAll(io.LimitReader(input, 257))
	if e != nil || len(raw) > 256 {
		return errors.New("could not read seed")
	}
	seed, e := base64.StdEncoding.Strict().DecodeString(strings.TrimSpace(string(raw)))
	if e != nil || len(seed) != ed25519.SeedSize {
		return errors.New("provide a base64 32-byte seed through stdin")
	}
	key := ed25519.NewKeyFromSeed(seed)
	if *printPublic {
		_, err := fmt.Fprintln(output, base64.StdEncoding.EncodeToString(key.Public().(ed25519.PublicKey)))
		return err
	}
	if want := os.Getenv("FCP_UPDATE_PUBLIC_KEY"); want != "" && want != base64.StdEncoding.EncodeToString(key.Public().(ed25519.PublicKey)) {
		return errors.New("signer does not match FCP_UPDATE_PUBLIC_KEY")
	}
	f, e := os.Open(*file)
	if e != nil {
		return e
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() || st.Size() < 1 || st.Size() > 8<<30 {
		return errors.New("invalid artifact")
	}
	h := sha256.New()
	n, e := io.Copy(h, f)
	if e != nil || n != st.Size() {
		return errors.New("cannot measure artifact")
	}
	a := remote.Artifact{Format: *format, Arch: *arch, Size: n, SHA256: hex.EncodeToString(h.Sum(nil))}
	p, e = p.Sign(key, *platform, remote.Update{Build: *build, Version: *version, Artifact: a})
	if e != nil {
		return e
	}
	out, e := os.OpenFile(*file+".fcp.json", os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0644)
	if e != nil {
		return e
	}
	e = json.NewEncoder(out).Encode(p)
	if closeErr := out.Close(); e == nil {
		e = closeErr
	}
	return e
}
