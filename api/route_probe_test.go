package api

import (
	"crypto/ed25519"
	"crypto/rand"
	"strings"
	"testing"
	"time"
)

func TestProbeScope(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(19000, 0)
	p := ProbePermit{
		ID: strings.Repeat("a", 48), Agent: "exit-1", Line: "one", Key: Hash([]byte("test key")),
		Expires: now.Add(ProbeLifetime).Unix(),
		Target:  &DiagnosticTarget{Name: "check", Host: "check.example.test", Path: "/health"},
	}
	token := p.Sign(priv)
	got, err := VerifyProbe(token, pub, p.Agent, now)
	if err != nil || got.Line != p.Line || got.Key != p.Key || got.Target == nil || *got.Target != *p.Target {
		t.Fatal("valid permit rejected")
	}
	if _, err := Verify(token, pub, p.Agent, p.Key, now); err == nil {
		t.Fatal("permit accepted as a customer grant")
	}
	reject := func(b []byte, agent string, at time.Time) {
		t.Helper()
		if _, err := VerifyProbe(b, pub, agent, at); err == nil {
			t.Fatal("accepted out-of-scope probe")
		}
	}
	grant := Claims{ID: "test", Agent: p.Agent, Key: p.Key, Line: p.Line, Issued: now.Unix(), Expires: p.Expires, Device: "device", Account: "user"}
	reject(grant.Sign(priv), p.Agent, now)
	reject(token, "exit-2", now)
	reject(token, p.Agent, now.Add(ProbeLifetime))
	reject(token, p.Agent, now.Add(-time.Minute))
	reject(token[:len(token)-1], p.Agent, now)
	reject(nil, p.Agent, now)
	token[len(token)-1] ^= 1
	reject(token, p.Agent, now)
	p.Target.Host = "127.0.0.1"
	reject(p.Sign(priv), p.Agent, now)
	p.Target = nil
	p.Line = ""
	reject(p.Sign(priv), p.Agent, now)
}
