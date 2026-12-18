package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"fastcat.local/platform/sdk/remote"
)

type publicFile struct {
	OSS remote.Bootstrap `json:"oss"`
}

// init creates a new, private directory; it cannot silently replace an existing trust root.
func initialize(dir, name, address string, now time.Time) error {
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	b := publicFile{remote.Bootstrap{Deployment: name, URLs: []string{address}, PublicKey: pub, Minimum: 1}}
	if err = b.OSS.Validate(); err != nil {
		return err
	}
	d := remote.Document{
		Format: remote.Format, Deployment: name, Revision: 1, Issued: now.Unix(), Expires: now.Add(7 * 24 * time.Hour).Unix(),
		API: "https://api.example.invalid", Sites: []string{"https://www.example.invalid"},
		Privacy: "https://www.example.invalid/privacy", Terms: "https://www.example.invalid/terms",
		Features: remote.Features{Latency: "number"}, Releases: []remote.Release{},
	}
	if err = d.Validate(); err != nil {
		return err
	}
	if err = os.Mkdir(dir, 0700); err != nil {
		return err
	}
	write := func(name string, v any) error {
		raw, e := json.MarshalIndent(v, "", "  ")
		if e != nil {
			return e
		}
		return os.WriteFile(filepath.Join(dir, name), append(raw, '\n'), 0600)
	}
	if err = write("bootstrap.json", b); err != nil {
		return err
	}
	if err = write("document.json", d); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "seed.b64"), []byte(base64.StdEncoding.EncodeToString(key.Seed())+"\n"), 0600)
}

// A previous signed document can be used as a template even after it expires.
// This operation only prepares a draft. It never signs or uploads anything.
func nextDraft(boot remote.Bootstrap, raw []byte, now time.Time) (remote.Document, error) {
	var l remote.Loader
	l.Bootstrap = boot
	l.Restore(raw, now)
	d := l.Last
	if d.Revision == 0 || d.Revision == 1<<63-1 {
		return remote.Document{}, errors.New("invalid base revision or signature")
	}
	d.Revision++
	d.Issued = now.Unix()
	d.Expires = now.Add(7 * 24 * time.Hour).Unix()
	return d, d.Validate()
}
