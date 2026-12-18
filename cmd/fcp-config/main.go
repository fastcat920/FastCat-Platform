// Command fcp-config signs a single public document off the serving host.
// Private seeds are read from a file descriptor on stdin, never argv.
package main

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"fastcat.local/platform/sdk/remote"
)

func load(path string, into any) error {
	b, e := readFile(path)
	if e != nil {
		return e
	}
	return remote.Decode(b, into)
}
func readFile(path string) ([]byte, error) {
	file, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer file.Close()
	raw, e := io.ReadAll(io.LimitReader(file, remote.MaxSize+1))
	if e != nil {
		return nil, e
	}
	if len(raw) > remote.MaxSize {
		return nil, remote.ErrInvalid
	}
	return raw, nil
}
func run(args []string) error {
	if len(args) == 4 && args[0] == "init" {
		return initialize(args[1], args[2], args[3], time.Now())
	}
	if len(args) < 2 {
		return errors.New("usage: fcp-config init dir deployment https-url | bootstrap bootstrap.json | sign bootstrap.json document.json < seed.b64 | verify/next/check-mirrors/check-artifacts bootstrap.json fastcat.json | prepare bootstrap.json draft.json package-dir | rollout bootstrap.json fastcat.json platform basis-points")
	}
	var conf publicFile
	if e := load(args[1], &conf); e != nil || conf.OSS.Validate() != nil {
		return remote.ErrInvalid
	}
	switch {
	case args[0] == "prepare" && len(args) == 4:
		var draft remote.Document
		if err := load(args[2], &draft); err != nil {
			return err
		}
		if err := prepare(conf.OSS, &draft, args[3], time.Now()); err != nil {
			return err
		}
		out := json.NewEncoder(os.Stdout)
		out.SetIndent("", "  ")
		return out.Encode(draft)
	case args[0] == "rollout" && len(args) == 5:
		raw, err := readFile(args[2])
		if err != nil {
			return err
		}
		draft, err := rollout(conf.OSS, raw, args[3], args[4], time.Now())
		if err != nil {
			return err
		}
		out := json.NewEncoder(os.Stdout)
		out.SetIndent("", "  ")
		return out.Encode(draft)
	case args[0] == "check-artifacts" && len(args) == 3:
		raw, err := readFile(args[2])
		if err != nil {
			return err
		}
		return checkArtifacts(context.Background(), conf.OSS, raw, nil, os.Stdout)
	case args[0] == "bootstrap" && len(args) == 2:
		return json.NewEncoder(os.Stdout).Encode(conf)
	case (args[0] == "verify" || args[0] == "next" || args[0] == "check-mirrors") && len(args) == 3:
		b, e := readFile(args[2])
		if e != nil {
			return e
		}
		if args[0] == "check-mirrors" {
			return checkMirrors(context.Background(), conf.OSS, b, nil, os.Stdout)
		}
		if args[0] == "next" {
			draft, e := nextDraft(conf.OSS, b, time.Now())
			if e != nil {
				return e
			}
			out := json.NewEncoder(os.Stdout)
			out.SetIndent("", "  ")
			return out.Encode(draft)
		}
		doc, e := conf.OSS.Verify(b, time.Now())
		if e != nil {
			return e
		}
		fmt.Printf("deployment=%s revision=%d digest=%s\n", doc.Deployment, doc.Revision, doc.Digest())
		return nil
	case args[0] == "sign" && len(args) == 3:
		var doc remote.Document
		if e := load(args[2], &doc); e != nil {
			return e
		}
		raw, e := io.ReadAll(io.LimitReader(os.Stdin, 256))
		if e != nil {
			return e
		}
		seed, e := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
		if e != nil || len(seed) != ed25519.SeedSize {
			return errors.New("expected base64 Ed25519 seed on stdin")
		}
		data, e := remote.Sign(doc, ed25519.NewKeyFromSeed(seed))
		if e != nil {
			return e
		}
		if _, e = conf.OSS.Verify(data, time.Now()); e != nil {
			return e
		}
		_, e = os.Stdout.Write(data)
		return e
	}
	return errors.New("invalid arguments")
}
func main() {
	if e := run(os.Args[1:]); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
