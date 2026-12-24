package api

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"time"
)

// A diagnostic permit can never be validated as a subscriber grant. Its
// audience is a single exit, with one line and an ephemeral device proof.
const probeDomain = "fastcat/route-check/v1\x00"
const ProbeBytes = 1024
const ProbeLifetime = 25 * time.Second

type ProbePermit struct {
	PolicyLine string            `json:"policy_line,omitempty"`
	ID         string            `json:"id"`
	Agent      string            `json:"agent"`
	Line       string            `json:"line"`
	Key        string            `json:"key"`
	Expires    int64             `json:"expires"`
	Target     *DiagnosticTarget `json:"target,omitempty"`
}

type ProbeReceipt struct {
	Permit []byte `json:"permit"`
	Usage  Usage  `json:"usage"`
}

func (p ProbePermit) Sign(key ed25519.PrivateKey) []byte {
	body, _ := json.Marshal(p)
	input := append([]byte(probeDomain), body...)
	return append(input, ed25519.Sign(key, input)...)
}

func IsProbe(token []byte) bool {
	return bytes.HasPrefix(token, []byte(probeDomain))
}

func VerifyProbe(token []byte, key ed25519.PublicKey, agent string, now time.Time) (ProbePermit, error) {
	var p ProbePermit
	end := len(token) - ed25519.SignatureSize
	if !IsProbe(token) || end <= len(probeDomain) || len(token) > 4096 || len(key) != ed25519.PublicKeySize ||
		!ed25519.Verify(key, token[:end], token[end:]) ||
		json.Unmarshal(token[len(probeDomain):end], &p) != nil ||
		p.Agent == "" || p.Agent != agent || p.Line == "" || len(p.ID) != 48 || len(p.Key) != 64 ||
		p.Expires <= now.Unix() || p.Expires > now.Add(ProbeLifetime+5*time.Second).Unix() ||
		(p.Target != nil && !CheckTargets([]DiagnosticTarget{*p.Target})) {
		return ProbePermit{}, Denied
	}
	return p, nil
}

// PolicyID resolves only the outbound rules. Identity, authorization and
// metering always use the logical line and its own grant.
func (v ProbePermit) PolicyID() string {
	if v.PolicyLine != "" {
		return v.PolicyLine
	}
	return v.Line
}
