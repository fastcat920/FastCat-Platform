// Package remote defines the sole public configuration format for FastCat apps.
// This document contains no credentials, sessions, grants or private routes.
package remote

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fastcat.local/platform/internal/strictjson"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const Format = "fastcat.public.v1"
const MaxSize = 256 << 10
const scope = "fastcat/public-config/v1\x00"

var (
	ErrInvalid     = errors.New("invalid public configuration")
	ErrSignature   = errors.New("untrusted public configuration")
	ErrExpired     = errors.New("public configuration expired")
	ErrUnavailable = errors.New("no approved configuration available")
	ErrConflict    = errors.New("conflicting configuration revision")
	ErrRollback    = errors.New("configuration rollback")
	slug           = regexp.MustCompile(`^[a-z][a-z0-9-]{1,47}$`)
	version        = regexp.MustCompile(`^(0|[1-9][0-9]{0,7})\.(0|[1-9][0-9]{0,7})\.(0|[1-9][0-9]{0,7})$`)
	hexDigest      = regexp.MustCompile(`^[a-f0-9]{64}$`)
)

type Bootstrap struct {
	Deployment string   `json:"deployment"`
	URLs       []string `json:"urls"`
	PublicKey  []byte   `json:"public_key"`
	Minimum    int64    `json:"minimum"`
}
type Features struct {
	Registration bool   `json:"registration"`
	Support      bool   `json:"support"`
	Latency      string `json:"latency"`
}
type Artifact struct {
	Arch   string `json:"arch"`
	Format string `json:"format"`
	URL    string `json:"url"`
	Size   int64  `json:"size,omitempty"`
	SHA256 string `json:"sha256,omitempty"`
}
type Release struct {
	Prompt        *PromptPolicy           `json:"prompt,omitempty"`
	Desktop       *DesktopPolicy          `json:"desktop,omitempty"`
	Proofs        map[string]DesktopProof `json:"proofs,omitempty"`
	Platform      string                  `json:"platform"`
	Version       string                  `json:"version"`
	Build         int64                   `json:"build"`
	RequiredBelow int64                   `json:"required_below,omitempty"`
	Rollout       int                     `json:"rollout_bps"`
	Notes         string                  `json:"notes"`
	Artifacts     []Artifact              `json:"artifacts"`
}
type Document struct {
	APIs       []string  `json:"-"`
	Format     string    `json:"format"`
	Deployment string    `json:"deployment"`
	Revision   int64     `json:"revision"`
	Issued     int64     `json:"issued"`
	Expires    int64     `json:"expires"`
	API        string    `json:"api"`
	Sites      []string  `json:"sites"`
	Privacy    string    `json:"privacy"`
	Terms      string    `json:"terms"`
	Features   Features  `json:"features"`
	Releases   []Release `json:"releases"`
}
type envelope struct {
	Document  Document `json:"document"`
	Signature []byte   `json:"signature"`
}

// Decode limits the public file before checking its exact field set.
func Decode(raw []byte, dest any) error {
	if strictjson.Decode(raw, dest, MaxSize) != nil {
		return ErrInvalid
	}
	return nil
}
func secure(s string, origin bool) bool {
	u, e := url.Parse(s)
	if e != nil || len(s) > 2048 || u.Scheme != "https" || u.Hostname() == "" || u.Opaque != "" || u.User != nil || u.Fragment != "" || u.RawQuery != "" || u.ForceQuery || strings.ContainsAny(s, "#\\ \r\n\t") || strings.HasSuffix(u.Host, ":") {
		return false
	}
	if p := u.Port(); p != "" {
		n, e := strconv.Atoi(p)
		if e != nil || n < 1 || n > 65535 {
			return false
		}
	}
	return !origin || u.Path == ""
}
func urls(list []string) bool {
	if len(list) == 0 || len(list) > 6 {
		return false
	}
	seen := map[string]bool{}
	for _, s := range list {
		if seen[s] || !secure(s, false) {
			return false
		}
		seen[s] = true
	}
	return true
}
func (b Bootstrap) Validate() error {
	if !slug.MatchString(b.Deployment) || len(b.PublicKey) != ed25519.PublicKeySize || bytes.Equal(b.PublicKey, make([]byte, 32)) || b.Minimum < 1 || !urls(b.URLs) {
		return ErrInvalid
	}
	return nil
}
func (b Bootstrap) Realm() string {
	return fmt.Sprintf("oss:%s:%x", b.Deployment, sha256.Sum256(b.PublicKey))
}

var formats = map[string]string{"macos-store": " appstore testflight ", "ios": " appstore testflight ", "tvos": " appstore testflight ", "macos": " dmg pkg ", "windows": " exe msi ", "linux": " deb rpm appimage ", "android": " apk "}

func supported(platform, arch string) bool {
	switch platform {
	case "ios", "tvos", "macos-store":
		return arch == "universal"
	case "android":
		return arch == "arm64" || arch == "armv7" || arch == "x64" || arch == "universal"
	case "linux", "windows", "macos":
		return arch == "arm64" || arch == "x64" || arch == "universal"
	}
	return false
}
func (a Artifact) valid(p string) bool {
	if !supported(p, a.Arch) || !secure(a.URL, false) || a.Format == "" || strings.Contains(a.Format, " ") || !strings.Contains(formats[p], " "+a.Format+" ") {
		return false
	}
	u, _ := url.Parse(a.URL)
	if p == "ios" || p == "tvos" || p == "macos-store" {
		if a.Size != 0 || a.SHA256 != "" || u.Path == "" || u.RawPath != "" {
			return false
		}
		if a.Format == "appstore" {
			return u.Host == "apps.apple.com" && strings.Contains(u.Path, "/app/")
		}
		return u.Host == "testflight.apple.com" && strings.HasPrefix(u.Path, "/join/") && len(u.Path) > len("/join/")
	}
	return a.Size > 0 && a.Size <= 8<<30 && hexDigest.MatchString(a.SHA256)
}
func (d Document) Validate() error {
	if d.Format != Format || !slug.MatchString(d.Deployment) || d.Revision < 1 || d.Issued < 1 || d.Expires <= d.Issued || d.Expires-d.Issued > 30*86400 || !secure(d.API, true) || !urls(d.Sites) || !secure(d.Privacy, false) || !secure(d.Terms, false) || d.Features.Latency != "number" && d.Features.Latency != "icon" || d.Releases == nil || len(d.Releases) > len(formats) {
		return ErrInvalid
	}
	// Installer authorization is confined to the authenticated panel release path.
	for _, v := range d.Releases {
		if v.Prompt != nil || v.Desktop != nil || v.Proofs != nil {
			return ErrInvalid
		}
	}
	return validateReleases(d.Releases)
}
func validateReleases(releases []Release) error {
	seen := map[string]bool{}
	for _, v := range releases {
		if !v.Prompt.valid(v.Platform) || !v.Desktop.valid(v) || seen[v.Platform] || !version.MatchString(v.Version) || v.Build < 1 || v.RequiredBelow < 0 || v.RequiredBelow > v.Build || v.Rollout < 0 || v.Rollout > 10000 || v.RequiredBelow > 0 && v.Rollout != 10000 || len(v.Notes) > 8192 || len(v.Artifacts) == 0 || len(v.Artifacts) > 4 {
			return ErrInvalid
		}
		seen[v.Platform] = true
		arch := map[string]bool{}
		for _, a := range v.Artifacts {
			if arch[a.Arch] || !a.valid(v.Platform) {
				return ErrInvalid
			}
			arch[a.Arch] = true
		}
	}
	return nil
}
func (d Document) Fresh(now time.Time) bool {
	return d.Issued <= now.Unix()+120 && d.Expires > now.Unix()
}
func (d Document) canonical() []byte {
	if d.Format == DiscoveryFormat {
		return d.discovery().canonical()
	}
	b, _ := json.Marshal(d)
	return append([]byte(scope), b...)
}
func (d Document) Digest() string { v := sha256.Sum256(d.canonical()); return hex.EncodeToString(v[:]) }
func Sign(d Document, key ed25519.PrivateKey) ([]byte, error) {
	if e := d.Validate(); e != nil || len(key) != ed25519.PrivateKeySize {
		return nil, ErrInvalid
	}
	raw, e := json.Marshal(envelope{d, ed25519.Sign(key, d.canonical())})
	if len(raw) > MaxSize {
		return nil, ErrInvalid
	}
	return raw, e
}
func (b Bootstrap) authenticate(raw []byte) (Document, error) {
	var env envelope
	if b.Validate() != nil {
		return Document{}, ErrInvalid
	}
	if Decode(raw, &env) != nil || env.Document.Format == DiscoveryFormat {
		return b.discovery(raw)
	}
	if env.Document.Format != Format {
		return Document{}, ErrInvalid
	}
	d := env.Document
	if d.Deployment != b.Deployment || !ed25519.Verify(b.PublicKey, d.canonical(), env.Signature) {
		return Document{}, ErrSignature
	}
	if d.Validate() != nil {
		return Document{}, ErrInvalid
	}
	if d.Revision < b.Minimum {
		return Document{}, ErrRollback
	}
	return d, nil
}

func (b Bootstrap) Verify(raw []byte, now time.Time) (Document, error) {
	d, e := b.authenticate(raw)
	if e != nil {
		return Document{}, e
	}
	if !d.Fresh(now) {
		return Document{}, ErrExpired
	}
	return d, nil
}
