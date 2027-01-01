// Package api defines the first-party wire format. Time values are Unix seconds.
// Passwords, session references and private keys never enter the network document.
package api

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

type Plan struct {
	Bandwidth int    `json:"bandwidth_mbps,omitempty"`
	ID        string `json:"id"`
	Name      string `json:"name"`
	Devices   int    `json:"devices"`
	Quota     int64  `json:"quota"`
}
type Account struct {
	Bandwidth  int    `json:"bandwidth_mbps,omitempty"`
	PlanName   string `json:"plan_name,omitempty"`
	PlanNameEN string `json:"plan_name_en,omitempty"`
	Avatar     string `json:"avatar,omitempty"`
	ID         string `json:"id,omitempty"`
	Email      string `json:"email"`
	Plan       string `json:"plan"`
	Expires    int64  `json:"expires"`
	Used       int64  `json:"used"`
	Period     int64  `json:"period"`
	ResetAt    int64  `json:"reset_at"`
	Quota      int64  `json:"quota"`
	Devices    int    `json:"devices"`
}
type NewAccount struct {
	Email    string `json:"email"`
	Password string `json:"password"`
	Plan     string `json:"plan"`
	Expires  int64  `json:"expires"`
}
type Login struct {
	Email    string `json:"email"`
	Password string `json:"password"`
	Name     string `json:"name"`
	Public   []byte `json:"public_key"`
}
type Device struct {
	VPNState     string `json:"vpn_state,omitempty"`
	Location     string `json:"location,omitempty"`
	LocationEN   string `json:"location_en,omitempty"`
	ISP          string `json:"isp,omitempty"`
	ISPEN        string `json:"isp_en,omitempty"`
	LocatedAt    int64  `json:"located_at,omitempty"`
	OSVersion    string `json:"os_version,omitempty"`
	Recent       bool   `json:"recent,omitempty"`
	ID           string `json:"id"`
	Name         string `json:"name"`
	Current      bool   `json:"current"`
	Platform     string `json:"platform,omitempty"`
	LastSeen     int64  `json:"last_seen,omitempty"`
	SessionState string `json:"session_state,omitempty"`
	Version      string `json:"version,omitempty"`
	Build        int64  `json:"build,omitempty"`
	State        string `json:"state,omitempty"`
	RemovedAt    int64  `json:"removed_at,omitempty"`
	RemovedBy    string `json:"removed_by,omitempty"`
	LastOnline   int64  `json:"last_online,omitempty"`
}
type Session struct {
	Token   string `json:"token"`
	Device  string `json:"device"`
	Expires int64  `json:"expires"`
}
type Line struct {
	RateBP     int64      `json:"rate_bp,omitempty"`
	Entrances  *Entrances `json:"entrances,omitempty"`
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Address    string     `json:"address"`
	ServerName string     `json:"server_name"`
}
type Provision struct {
	Line  Line   `json:"line"`
	Agent string `json:"agent"`
	Plan  string `json:"plan"`
}
type Agent struct {
	ID     string `json:"id"`
	Secret string `json:"secret"`
}
type Network struct {
	Library       *RuleManifest      `json:"ruleLibrary,omitempty"`
	Routing       *ClientRouting     `json:"routing,omitempty"`
	RoutingDigest string             `json:"routingDigest,omitempty"`
	Unavailable   string             `json:"unavailable,omitempty"`
	Checks        []DiagnosticTarget `json:"checks,omitempty"`
	Version       string             `json:"version"`
	Lines         []Line             `json:"lines"`
	Groups        []Group            `json:"groups,omitempty"`
	Trust         []byte             `json:"trust,omitempty"`
}
type RequestGrant struct {
	Line string `json:"line"`
}
type Grant struct {
	// Each variant has the same grant ID and permissions. Only the entrance
	// label differs. A legacy client can keep using Token.
	Via     map[string][]byte `json:"via,omitempty"`
	Token   []byte            `json:"token"`
	ID      string            `json:"id"`
	Expires int64             `json:"expires"`
}
type Claims struct {
	PolicyLine string `json:"policy_line,omitempty"`
	Entrance   string `json:"entrance,omitempty"`
	ID         string `json:"id"`
	Account    string `json:"account"`
	Device     string `json:"device"`
	Key        string `json:"key"`
	Agent      string `json:"agent"`
	Line       string `json:"line"`
	Expires    int64  `json:"expires"`
	Issued     int64  `json:"issued"`
}
type Snapshot struct {
	// Per-grant device rates in decimal Mbps. Missing grants have no plan cap.
	Bandwidth map[string]int `json:"bandwidth_mbps,omitempty"`
	Active    []string       `json:"active"`
}
type Usage struct {
	Entrance string `json:"entrance,omitempty"`
	ID       string `json:"id"`
	Grant    string `json:"grant"`
	Up       int64  `json:"up"`
	Down     int64  `json:"down"`
}
type Result struct {
	OK bool `json:"ok"`
}
type Error struct {
	Code string `json:"code"`
}

func (e Error) Error() string { return e.Code }

func Hash(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }
func Proof(method, path, token, nonce string, body []byte) []byte {
	return []byte(fmt.Sprintf("fcp-request-1\n%s\n%s\n%s\n%s\n%s", method, path, Hash([]byte(token)), nonce, Hash(body)))
}

const domain = "fastcat/line-grant/v1."

func (c Claims) Sign(k ed25519.PrivateKey) []byte {
	body, _ := json.Marshal(c)
	input := domain + base64.RawURLEncoding.EncodeToString(body)
	return append(ed25519.Sign(k, []byte(input)), body...)
}

var Denied = errors.New("invalid grant")

func Verify(token []byte, key ed25519.PublicKey, agent, deviceKey string, now time.Time) (Claims, error) {
	var c Claims
	if len(key) != ed25519.PublicKeySize || len(token) <= ed25519.SignatureSize || len(token) > 4096 {
		return c, Denied
	}
	sig, body := token[:ed25519.SignatureSize], token[ed25519.SignatureSize:]
	input := domain + base64.RawURLEncoding.EncodeToString(body)
	if !ed25519.Verify(key, []byte(input), sig) || json.Unmarshal(body, &c) != nil || c.Agent != agent || c.Key != deviceKey || c.ID == "" || c.Line == "" || c.Device == "" || c.Account == "" || c.Issued > now.Unix()+30 || c.Expires <= now.Unix() || c.Expires <= c.Issued || c.Expires > c.Issued+3600 {
		return Claims{}, Denied
	}
	return c, nil
}

// PolicyID resolves only the outbound rules. Identity, authorization and
// metering always use the logical line and its own grant.
func (v Claims) PolicyID() string {
	if v.PolicyLine != "" {
		return v.PolicyLine
	}
	return v.Line
}
