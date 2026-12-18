// Package maintenance verifies panel approvals independently of the root-owned
// release key. A valid approval never authorizes a shell, URL or arbitrary file.
package maintenance

import (
	"crypto/ed25519"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/release"
)

var buildTag = regexp.MustCompile(`^[0-9]{1,5}\.[0-9]{1,5}\.[0-9]{1,5}\+[1-9][0-9]{0,18}$`)
var digest = regexp.MustCompile("^[0-9a-f]{64}$")
var taskID = regexp.MustCompile("^[0-9a-f]{48}$")
var machine = regexp.MustCompile("^[a-z0-9]([a-z0-9-]{0,46}[a-z0-9])?$")

func Tag(m release.Manifest) string {
	if m.Build < 1 {
		return ""
	}
	return m.Version + "+" + strconv.FormatInt(m.Build, 10)
}
func Build(s string) int64 {
	if !buildTag.MatchString(s) {
		return 0
	}
	_, number, _ := strings.Cut(s, "+")
	n, e := strconv.ParseInt(number, 10, 64)
	if e != nil {
		return 0
	}
	return n
}
func ValidReceipt(r api.AgentReceipt) bool {
	if r.Seq < 0 || r.Highest < 1 || Build(r.Current) < 1 || Build(r.Current) > r.Highest || r.Previous != "" && (Build(r.Previous) < 1 || Build(r.Previous) > r.Highest) {
		return false
	}
	if r.Seq == 0 {
		return r.ID == "" && r.State == "" && r.Reason == ""
	}
	if !taskID.MatchString(r.ID) {
		return false
	}
	switch r.State {
	case "running", "succeeded":
		return r.Reason == ""
	case "failed":
		switch r.Reason {
		case "release", "restart", "rollback", "download", "verification", "self_test", "restored", "interrupted", "version_changed":
			return true
		}
	}
	return false
}

func message(c api.AgentCommand) []byte {
	c.Signature = nil
	b, _ := json.Marshal(c)
	return append([]byte("FastCat machine maintenance v1\x00"), b...)
}
func Sign(key ed25519.PrivateKey, c api.AgentCommand) api.AgentCommand {
	c.Signature = ed25519.Sign(key, message(c))
	return c
}
func Verify(pin api.CommandPin, c api.AgentCommand, last int64, now time.Time) bool {
	if !machine.MatchString(pin.Host) || pin.Host != c.Host || len(pin.Key) != ed25519.PublicKeySize || !taskID.MatchString(c.ID) || c.Seq <= last || c.Seq < 1 ||
		c.Issued < now.Unix()-120 || c.Issued > now.Unix()+15 || c.Expires <= now.Unix() || c.Expires > c.Issued+120 || c.Expires <= c.Issued || Build(c.From) == 0 || Build(c.To) == 0 {
		return false
	}
	switch c.Action {
	case "check", "restart":
		if c.From != c.To || c.SHA != "" {
			return false
		}
	case "upgrade":
		if Build(c.To) <= Build(c.From) || !digest.MatchString(c.SHA) {
			return false
		}
	case "rollback":
		if c.From == c.To || c.SHA != "" {
			return false
		}
	default:
		return false
	}
	return ed25519.Verify(pin.Key, message(c), c.Signature)
}
