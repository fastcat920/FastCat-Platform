// Package mobilepush sends generic support alerts. It never receives chat
// messages, customer contacts, links, or a destination URL from a caller.
package mobilepush

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"os"
	"regexp"
	"strings"
)

const (
	StaffAPNs = "staff_apns"
	UserAPNs  = "user_apns"
	UserFCM   = "user_fcm"
)

func Valid(channel string) bool {
	return channel == StaffAPNs || channel == UserAPNs || channel == UserFCM
}

type Metadata struct {
	KeyID       string `json:"key_id,omitempty"`
	TeamID      string `json:"team_id,omitempty"`
	Topic       string `json:"topic,omitempty"`
	ProjectID   string `json:"project_id,omitempty"`
	ClientEmail string `json:"client_email,omitempty"`
}
type Config struct {
	Metadata
	Credential string `json:"credential"`
}
type firebase struct {
	Type    string `json:"type"`
	Project string `json:"project_id"`
	Email   string `json:"client_email"`
	Key     string `json:"private_key"`
}

var (
	appleID     = regexp.MustCompile(`^[A-Z0-9]{10}$`)
	topic       = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9.-]{1,199}$`)
	project     = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{3,100}$`)
	email       = regexp.MustCompile(`^[A-Za-z0-9._+-]+@[a-z0-9-]+\.iam\.gserviceaccount\.com$`)
	ErrKey      = errors.New("invalid push credentials")
	ErrMetadata = errors.New("invalid push application parameters")
)

func parseKey(raw string) (any, error) {
	block, rest := pem.Decode([]byte(raw))
	if block == nil || block.Type != "PRIVATE KEY" || len(strings.TrimSpace(string(rest))) > 0 {
		return nil, ErrKey
	}
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, ErrKey
	}
	return key, nil
}

// Normalize stores only the required fields. In particular, a service-account
// file cannot point OAuth or push requests at a server of its choice.
func Normalize(channel string, meta Metadata, credential string) (Config, error) {
	if !Valid(channel) {
		return Config{}, ErrMetadata
	}
	if channel == UserFCM {
		var service firebase
		if len(credential) > 65536 || json.Unmarshal([]byte(credential), &service) != nil || service.Type != "service_account" || !project.MatchString(service.Project) || len(service.Email) > 256 || !email.MatchString(service.Email) {
			return Config{}, ErrKey
		}
		k, err := parseKey(service.Key)
		key, ok := k.(*rsa.PrivateKey)
		if err != nil || !ok || key.N.BitLen() < 2048 || key.N.BitLen() > 8192 {
			return Config{}, ErrKey
		}
		raw, _ := json.Marshal(service)
		return Config{Metadata: Metadata{ProjectID: service.Project, ClientEmail: service.Email}, Credential: string(raw)}, nil
	}
	if !appleID.MatchString(meta.KeyID) || !appleID.MatchString(meta.TeamID) || !topic.MatchString(meta.Topic) {
		return Config{}, ErrMetadata
	}
	if len(credential) > 16384 {
		return Config{}, ErrKey
	}
	k, err := parseKey(credential)
	if key, ok := k.(*ecdsa.PrivateKey); err != nil || !ok || key.Curve != elliptic.P256() {
		return Config{}, ErrKey
	}
	return Config{Metadata: Metadata{KeyID: meta.KeyID, TeamID: meta.TeamID, Topic: meta.Topic}, Credential: credential}, nil
}

// Environment preserves the separate Support and member application keys.
func Environment(channel string) (Config, error) {
	prefix := "APNS_"
	if channel == UserAPNs {
		prefix = "USER_APNS_"
	}
	path := os.Getenv(prefix + "KEY_FILE")
	meta := Metadata{KeyID: os.Getenv(prefix + "KEY_ID"), TeamID: os.Getenv(prefix + "TEAM_ID"), Topic: os.Getenv(prefix + "TOPIC")}
	if channel == UserFCM {
		meta = Metadata{}
		path = os.Getenv("USER_FCM_SERVICE_ACCOUNT_FILE")
	}
	if path == "" {
		return Config{Metadata: meta}, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return Config{Metadata: meta}, ErrKey
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 65537))
	if err != nil {
		return Config{Metadata: meta}, ErrKey
	}
	return Normalize(channel, meta, string(b))
}
