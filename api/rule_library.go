package api

import (
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"fastcat.local/platform/network/split"
)

type RuleFile struct {
	Digest   string  `json:"digest"`
	Size     int     `json:"size"`
	Count    int     `json:"count"`
	Coverage float64 `json:"coverage"`
}
type RuleSet [3]RuleFile
type RuleManifest struct {
	Format    int     `json:"format"`
	Revision  int64   `json:"revision"`
	Files     RuleSet `json:"files"`
	Key       []byte  `json:"key"`
	Signature []byte  `json:"signature"`
}

func (m RuleManifest) message() []byte {
	m.Signature = nil
	b, _ := json.Marshal(m)
	return append([]byte("FastCat/rule-library/v1\x00"), b...)
}
func (m *RuleManifest) Sign(k ed25519.PrivateKey) {
	m.Key = k.Public().(ed25519.PublicKey)
	m.Signature = ed25519.Sign(k, m.message())
}
func (m RuleManifest) Valid() bool {
	if m.Format != 1 || m.Revision < 1 || len(m.Key) != ed25519.PublicKeySize || !ed25519.Verify(m.Key, m.message(), m.Signature) {
		return false
	}
	for _, f := range m.Files {
		if _, e := hex.DecodeString(f.Digest); e != nil || len(f.Digest) != 64 || f.Size <= 0 || f.Size > split.MaxPacked || f.Count < 1 {
			return false
		}
	}
	return true
}
