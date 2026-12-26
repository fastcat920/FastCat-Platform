package remote

import (
	"crypto/ed25519"
	"encoding/json"
	"strings"
	"time"
)

const DiscoveryFormat = "fastcat.public.v2"

// Array order is the failover priority. No release or business fields are accepted.
type discovery struct {
	Format     string   `json:"format"`
	Deployment string   `json:"deployment"`
	Revision   int64    `json:"revision"`
	Issued     int64    `json:"issued"`
	Expires    int64    `json:"expires"`
	APIs       []string `json:"apis"`
}
type signedDiscovery struct {
	Document  discovery `json:"document"`
	Signature []byte    `json:"signature"`
}

func (d Document) discovery() discovery {
	return discovery{d.Format, d.Deployment, d.Revision, d.Issued, d.Expires, d.APIs}
}
func (d discovery) canonical() []byte {
	raw, _ := json.Marshal(d)
	return append([]byte("fastcat/public-config/v2\x00"), raw...)
}
func ValidOrigins(list []string) bool {
	if !urls(list) {
		return false
	}
	seen := map[string]bool{}
	for _, v := range list {
		if !secure(v, true) || len(v) > 512 || seen[strings.ToLower(v)] {
			return false
		}
		seen[strings.ToLower(v)] = true
	}
	return true
}
func (d discovery) valid() bool {
	return d.Format == DiscoveryFormat && slug.MatchString(d.Deployment) && d.Revision > 0 && d.Issued > 0 && d.Expires > d.Issued && d.Expires-d.Issued <= 30*86400 && ValidOrigins(d.APIs)
}
func SignDiscovery(deployment string, revision int64, now time.Time, apis []string, key ed25519.PrivateKey) ([]byte, error) {
	d := discovery{DiscoveryFormat, deployment, revision, now.Unix(), now.Add(30 * 24 * time.Hour).Unix(), apis}
	if !d.valid() || len(key) != ed25519.PrivateKeySize {
		return nil, ErrInvalid
	}
	return json.Marshal(signedDiscovery{d, ed25519.Sign(key, d.canonical())})
}
func (b Bootstrap) discovery(raw []byte) (Document, error) {
	var env signedDiscovery
	if Decode(raw, &env) != nil || !env.Document.valid() {
		return Document{}, ErrInvalid
	}
	d := env.Document
	if d.Deployment != b.Deployment || !ed25519.Verify(b.PublicKey, d.canonical(), env.Signature) {
		return Document{}, ErrSignature
	}
	if d.Revision < b.Minimum {
		return Document{}, ErrRollback
	}
	primary := d.APIs[0]
	return Document{Format: d.Format, Deployment: d.Deployment, Revision: d.Revision, Issued: d.Issued, Expires: d.Expires, API: primary, APIs: d.APIs, Sites: []string{primary}, Privacy: primary + "/privacy", Terms: primary + "/terms", Features: Features{Latency: "number"}, Releases: []Release{}}, nil
}
