package remote

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
)

const UpdaterABI = 1

// InstallationStatus deliberately distinguishes unsigned, manual releases from
// broken automatic releases. An invalid signature cannot fall back to execution.
func (u Update) InstallationStatus(public string, t Target, osRelease string) string {
	if u.Desktop == nil || !u.Desktop.AutoInstall {
		return ""
	}
	if public == "" {
		return "key"
	}
	if u.VerifyDesktop(public, t) != nil {
		return "untrusted"
	}
	if u.Proof.MinimumUpdater > UpdaterABI {
		return "updater"
	}
	if !meetsMinimum(osRelease, u.Proof.MinimumOS) {
		return "system"
	}
	return "verified"
}

func meetsMinimum(actual, minimum string) bool {
	if minimum == "" {
		return true
	}
	if !osVersion.MatchString(actual) || !osVersion.MatchString(minimum) {
		return false
	}
	a, b := strings.Split(actual, "."), strings.Split(minimum, ".")
	for i := 0; i < len(b); i++ {
		v := 0
		if i < len(a) {
			v, _ = strconv.Atoi(a[i])
		}
		want, _ := strconv.Atoi(b[i])
		if v != want {
			return v > want
		}
	}
	return true
}

// The updater key is injected at build time. It is never read from a server response.
// Empty is a download-only build. This key is separate from the bootstrap trust root.
var DesktopKey string

func ParseDesktopKey(s string) (ed25519.PublicKey, error) {
	key, err := base64.StdEncoding.Strict().DecodeString(s)
	if err != nil || len(key) != ed25519.PublicKeySize || bytes.Equal(key, make([]byte, ed25519.PublicKeySize)) {
		return nil, ErrSignature
	}
	return ed25519.PublicKey(key), nil
}

func DirectDesktop(p string) bool { return p == "linux" || p == "windows" || p == "macos" }

type DesktopPolicy struct {
	Title          string `json:"title,omitempty"`
	Mode           string `json:"mode"`
	AutoInstall    bool   `json:"auto_install"`
	Background     bool   `json:"background"`
	ResumeVPN      bool   `json:"resume_vpn"`
	Ignore         bool   `json:"ignore"`
	ReminderHours  int    `json:"reminder_hours"`
	Notify         bool   `json:"notify"`
	AutoRollout    bool   `json:"auto_rollout"`
	AutoPause      bool   `json:"auto_pause"`
	MinSamples     int    `json:"min_samples"`
	FailurePercent int    `json:"failure_percent"`
}

func (p *DesktopPolicy) valid(v Release) bool {
	if p == nil {
		return len(v.Proofs) == 0
	}
	if !DirectDesktop(v.Platform) || len(p.Title) > 240 || strings.ContainsAny(p.Title, "\r\n") || p.ReminderHours < 1 || p.ReminderHours > 720 {
		return false
	}
	if p.AutoRollout && (!p.AutoInstall || !p.AutoPause) {
		return false
	}
	if p.AutoPause && (p.MinSamples < 10 || p.MinSamples > 1000000 || p.FailurePercent < 1 || p.FailurePercent > 100) {
		return false
	}
	switch p.Mode {
	case "normal", "recommended":
	case "silent":
		if !p.AutoInstall || !p.Background || v.RequiredBelow != 0 {
			return false
		}
	default:
		return false
	}
	if !p.AutoInstall {
		return len(v.Proofs) == 0
	}
	// A draft may be measured before proofs are acquired. Catalog.Validate requires all of them.
	for _, a := range v.Artifacts {
		if !InstallFormat(v.Platform, a.Format, a.Arch) {
			return false
		}
	}
	return true
}

// Keep arbitrary installers and shell commands out of the self-replacement path.
func InstallFormat(platform, format, arch string) bool {
	if !supported(platform, arch) {
		return false
	}
	switch platform {
	case "windows":
		return arch != "universal" && (format == "exe" || format == "msi")
	case "linux":
		return arch != "universal" && (format == "appimage" || format == "deb" || format == "rpm")
	case "macos":
		return format == "dmg"
	}
	return false
}

type DesktopProof struct {
	Signature      string `json:"signature"`
	Sparkle        string `json:"sparkle,omitempty"`
	MinimumOS      string `json:"minimum_os,omitempty"`
	MinimumUpdater int    `json:"minimum_updater"`
}

var osVersion = regexp.MustCompile(`^[0-9]{1,6}(\.[0-9]{1,6}){0,3}$`)

func (p DesktopProof) wellFormed(platform string) bool {
	if p.MinimumUpdater < 1 || p.MinimumUpdater > 10000 || p.MinimumOS != "" && !osVersion.MatchString(p.MinimumOS) {
		return false
	}
	if platform != "macos" {
		return p.Sparkle == ""
	}
	sig, e := base64.StdEncoding.Strict().DecodeString(p.Sparkle)
	return e == nil && len(sig) == ed25519.SignatureSize
}

// Metadata is bound to the payload, target and update protocol. Mirrors, rollout
// and release notes may change without the private build key.
func (p DesktopProof) message(platform string, u Update) ([]byte, error) {
	a := u.Artifact
	if !p.wellFormed(platform) || !InstallFormat(platform, a.Format, a.Arch) || !version.MatchString(u.Version) || u.Build < 1 || u.Build > 2100000000 || a.Size < 1 || a.Size > 8<<30 || !hexDigest.MatchString(a.SHA256) {
		return nil, ErrInvalid
	}
	return json.Marshal([]any{"fastcat.desktop.update.v1", platform, u.Version, u.Build, a.Arch, a.Format, a.Size, a.SHA256, p.MinimumOS, p.MinimumUpdater, p.Sparkle})
}
func (p DesktopProof) Sign(key ed25519.PrivateKey, platform string, u Update) (DesktopProof, error) {
	msg, err := p.message(platform, u)
	if err != nil || len(key) != ed25519.PrivateKeySize {
		return DesktopProof{}, ErrInvalid
	}
	p.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(key, msg))
	return p, nil
}
func (p DesktopProof) Verify(public, platform string, u Update) error {
	key, e := ParseDesktopKey(public)
	if e != nil {
		return e
	}
	msg, err := p.message(platform, u)
	if err != nil {
		return err
	}
	sig, e := base64.StdEncoding.Strict().DecodeString(p.Signature)
	if e != nil || !ed25519.Verify(key, msg, sig) {
		return ErrSignature
	}
	return nil
}
func (u Update) VerifyDesktop(public string, target Target) error {
	if u.Desktop == nil || !u.Desktop.AutoInstall || u.Proof == nil || !target.Valid() || u.Build <= target.Build || u.Artifact.Arch != "universal" && u.Artifact.Arch != target.Arch || !u.Artifact.valid(target.Platform) {
		return ErrInvalid
	}
	return u.Proof.Verify(public, target.Platform, u)
}
