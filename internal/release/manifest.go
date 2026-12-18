// Package release authenticates immutable artifacts independently of their source.
package release

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strings"
)

type Metadata struct {
	Component string `json:"component"`
	Version   string `json:"version"`
	Build     int64  `json:"build"`
	OS        string `json:"os"`
	Arch      string `json:"arch"`
	Size      int64  `json:"size"`
	SHA       string `json:"sha256"`
}
type Manifest struct {
	Metadata
	Signature []byte `json:"signature"`
}

var ErrInvalid = errors.New("invalid release manifest or artifact")
var version = regexp.MustCompile(`^[0-9]{1,5}\.[0-9]{1,5}\.[0-9]{1,5}$`)
var atom = regexp.MustCompile("^[a-z][a-z0-9_-]{0,40}$")

const maxArtifact int64 = 2 << 30

func (m Metadata) message() ([]byte, error) {
	if !version.MatchString(m.Version) || !atom.MatchString(m.Component) || !atom.MatchString(m.OS) || !atom.MatchString(m.Arch) || m.Size < 1 || m.Size > maxArtifact || m.Build < 1 || len(m.SHA) != 64 || m.SHA != strings.ToLower(m.SHA) {
		return nil, ErrInvalid
	}
	if _, e := hex.DecodeString(m.SHA); e != nil {
		return nil, ErrInvalid
	}
	b, e := json.Marshal(m)
	return append([]byte("FastCat artifact v1\x00"), b...), e
}
func measure(src io.Reader) (int64, string, error) {
	h := sha256.New()
	n, e := io.Copy(h, io.LimitReader(src, maxArtifact+1))
	return n, hex.EncodeToString(h.Sum(nil)), e
}
func Sign(key ed25519.PrivateKey, m Metadata, src io.Reader) (Manifest, error) {
	if len(key) != ed25519.PrivateKeySize {
		return Manifest{}, ErrInvalid
	}
	n, sha, e := measure(src)
	if e != nil {
		return Manifest{}, e
	}
	m.Size = n
	m.SHA = sha
	b, e := m.message()
	if e != nil {
		return Manifest{}, e
	}
	return Manifest{Metadata: m, Signature: ed25519.Sign(key, b)}, nil
}
func (m Manifest) Verify(key ed25519.PublicKey) error {
	b, e := m.Metadata.message()
	if e != nil || len(key) != ed25519.PublicKeySize || !ed25519.Verify(key, b, m.Signature) {
		return ErrInvalid
	}
	return nil
}
func (m Manifest) Check(src io.Reader) error {
	n, sha, e := measure(src)
	if e != nil || n != m.Size || sha != m.SHA {
		return ErrInvalid
	}
	return nil
}
