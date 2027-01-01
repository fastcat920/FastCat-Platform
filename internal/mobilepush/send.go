package mobilepush

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"
)

const oauthURL = "https://oauth2.googleapis.com/token"

type Sender struct {
	// Tests supply an isolated RoundTripper. Production uses Go's normal
	// verified HTTPS transport, with HTTP/2 negotiated for APNs.
	Transport http.RoundTripper
	mu        sync.Mutex
	cache     map[[32]byte]bearer
}
type bearer struct {
	value string
	until time.Time
}

// ChatAlert belongs exclusively inside aps.alert. It is never notification
// metadata, a destination, a log field or a channel template.
type ChatAlert struct{ Title, Body string }

type Message struct {
	Chat                                     *ChatAlert `json:"-"`
	Silent, Support                          bool
	Assist                                   bool
	Expires                                  int64
	Platform                                 string
	Token, Environment, Language, Thread, ID string
	Notice                                   string
	Unread                                   int
}

type Result struct {
	Unconfirmed bool
	Accepted    bool
	Retire      bool
	Permanent   bool
	Code        string
	RetryAfter  int
}

func (s *Sender) post(ctx context.Context, addr string, data []byte, h http.Header) (int, []byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, "POST", addr, bytes.NewReader(data))
	if err != nil {
		return 0, nil, 0, err
	}
	req.Header = h
	client := http.Client{Transport: s.Transport, Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	r, err := client.Do(req)
	if err != nil {
		return 0, nil, 0, err
	}
	defer r.Body.Close()
	if (req.URL.Host == "api.push.apple.com" || req.URL.Host == "api.sandbox.push.apple.com") && r.ProtoMajor != 2 {
		return 0, nil, 0, errors.New("HTTP/2 required")
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, 65537))
	if err != nil || len(b) > 65536 {
		return 0, nil, 0, errors.New("invalid provider response")
	}
	wait, _ := strconv.Atoi(r.Header.Get("Retry-After"))
	if at, err := http.ParseTime(r.Header.Get("Retry-After")); err == nil {
		wait = int(time.Until(at).Seconds()) + 1
	}
	return r.StatusCode, b, min(86400, max(wait, 0)), nil
}
func encode(x any) string {
	b, _ := json.Marshal(x)
	return base64.RawURLEncoding.EncodeToString(b)
}
func (s *Sender) access(ctx context.Context, c Config, fp [32]byte) (string, error) {
	now := time.Now()
	s.mu.Lock()
	cached, ok := s.cache[fp]
	s.mu.Unlock()
	if ok && now.Before(cached.until) {
		return cached.value, nil
	}
	var auth bearer
	if c.ProjectID == "" {
		raw, err := parseKey(c.Credential)
		key, ok := raw.(*ecdsa.PrivateKey)
		if err != nil || !ok {
			return "", ErrKey
		}
		jwt := encode(map[string]string{"alg": "ES256", "kid": c.KeyID}) + "." + encode(map[string]any{"iss": c.TeamID, "iat": now.Unix()})
		hash := sha256.Sum256([]byte(jwt))
		r, t, err := ecdsa.Sign(rand.Reader, key, hash[:])
		if err != nil {
			return "", err
		}
		data := make([]byte, 64)
		r.FillBytes(data[:32])
		t.FillBytes(data[32:])
		auth = bearer{jwt + "." + base64.RawURLEncoding.EncodeToString(data), now.Add(45 * time.Minute)}
	} else {
		var sa firebase
		if json.Unmarshal([]byte(c.Credential), &sa) != nil {
			return "", ErrKey
		}
		raw, err := parseKey(sa.Key)
		key, ok := raw.(*rsa.PrivateKey)
		if err != nil || !ok {
			return "", ErrKey
		}
		jwt := encode(map[string]string{"alg": "RS256", "typ": "JWT"}) + "." + encode(map[string]any{"iss": c.ClientEmail, "scope": "https://www.googleapis.com/auth/firebase.messaging", "aud": oauthURL, "iat": now.Unix(), "exp": now.Unix() + 3600})
		hash := sha256.Sum256([]byte(jwt))
		sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, hash[:])
		if err != nil {
			return "", err
		}
		form := url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"}, "assertion": {jwt + "." + base64.RawURLEncoding.EncodeToString(sig)}}
		status, body, _, err := s.post(ctx, oauthURL, []byte(form.Encode()), http.Header{"Content-Type": {"application/x-www-form-urlencoded"}})
		if err != nil {
			return "", err
		}
		var reply struct {
			Token string `json:"access_token"`
			Age   int    `json:"expires_in"`
		}
		if status != 200 || json.Unmarshal(body, &reply) != nil || reply.Token == "" || reply.Age <= 0 {
			return "", ErrKey
		}
		auth = bearer{reply.Token, now.Add(time.Duration(min(3600, reply.Age)-60) * time.Second)}
	}
	s.mu.Lock()
	if s.cache == nil {
		s.cache = make(map[[32]byte]bearer)
	}
	for k, v := range s.cache {
		if !now.Before(v.until) || len(s.cache) >= 16 {
			delete(s.cache, k)
		}
	}
	s.cache[fp] = auth
	s.mu.Unlock()
	return auth.value, nil
}

func (s *Sender) Probe(ctx context.Context, channel string, c Config) Result {
	m := Message{Thread: "probe", ID: "probe", Token: "0000000000000000000000000000000000000000000000000000000000000000"}
	if channel == UserFCM {
		m.Token = "support_connection_probe_not_a_device_token"
	}
	r := s.send(ctx, channel, c, m, true)
	if r.Accepted || r.Retire && r.Code != "DeviceTokenNotForTopic" || channel == UserFCM && r.Code == "INVALID_ARGUMENT" {
		return Result{Accepted: true, Code: "PROVIDER_REACHED"}
	}
	return r
}
func (s *Sender) Send(ctx context.Context, channel string, c Config, m Message) Result {
	return s.send(ctx, channel, c, m, false)
}

func (s *Sender) send(ctx context.Context, channel string, c Config, m Message, probe bool) Result {
	if !Valid(channel) || c.Credential == "" || ((channel == UserFCM) != (c.ProjectID != "")) {
		return Result{Code: "INVALID_CREDENTIALS"}
	}
	fp := sha256.Sum256([]byte(c.KeyID + "\x00" + c.TeamID + "\x00" + c.Credential))
	access, err := s.access(ctx, c, fp)
	if errors.Is(err, ErrKey) {
		return Result{Code: "INVALID_CREDENTIALS"}
	}
	if err != nil {
		return Result{Code: "CONNECTION_FAILED"}
	}
	msg, kind := "客服有一条新回复", "support.reply"
	if m.Language == "en" {
		msg = "You have a new reply from support"
	}
	if channel == StaffAPNs {
		msg, kind = "收到一条新的访客消息", "conversation.message"
		if m.Language == "en" {
			msg = "New visitor message"
		}
	}
	brand := "快猫"
	title := "快猫客服"
	if m.Language == "en" {
		brand, title = "FastCat", "FastCat Support"
	}
	if m.Notice != "" {
		title, msg, kind = brand, m.Notice, "notification"
	}
	if m.Assist {
		msg = "请打开客服会话查看待确认的请求"
		if m.Language == "en" {
			msg = "Open support to review a pending request"
		}
	}
	now := time.Now().Unix()
	expires := now + 3600
	if m.Expires > 0 {
		expires = min(expires, m.Expires)
	}
	if expires <= now {
		return Result{Permanent: true, Code: "EXPIRED"}
	}
	h := http.Header{"Content-Type": {"application/json"}}
	var addr string
	var payload map[string]any
	if channel == UserFCM {
		addr = "https://fcm.googleapis.com/v1/projects/" + c.ProjectID + "/messages:send"
		h.Set("Authorization", "Bearer "+access)
		payload = map[string]any{"message": map[string]any{
			"token": m.Token, "data": map[string]string{"type": kind, "messageId": m.ID, "conversationId": m.Thread, "unreadCount": strconv.Itoa(m.Unread), "silent": strconv.FormatBool(m.Silent), "support": strconv.FormatBool(m.Support)},
			"android": map[string]string{"priority": "HIGH", "ttl": strconv.FormatInt(expires-now, 10) + "s"},
		}}
		if m.Notice != "" {
			payload["message"].(map[string]any)["data"].(map[string]string)["title"] = msg
		}
		if probe {
			payload["validate_only"] = true
		}
	} else {
		addr = "https://api.push.apple.com"
		if m.Environment == "sandbox" {
			addr = "https://api.sandbox.push.apple.com"
		}
		addr += "/3/device/" + m.Token
		h.Set("Authorization", "bearer "+access)
		topic := c.Topic
		if channel == UserAPNs && c.Topic == "com.fastcat.platform.mobile" {
			if extra, ok := map[string]string{"macos": "mac", "macos-vpn": "macstore", "tvos": "tv"}[m.Platform]; ok {
				topic = "com.fastcat.platform." + extra
			}
		}
		h.Set("apns-topic", topic)
		h.Set("apns-push-type", "alert")
		h.Set("apns-priority", "10")
		h.Set("apns-expiration", strconv.FormatInt(expires, 10))
		if probe {
			msg = "Connection probe"
		} else if m.Support && m.Chat != nil && m.Chat.Title != "" && m.Chat.Body != "" &&
			(channel == StaffAPNs || channel == UserAPNs && m.Platform == "ios") {
			title, msg = m.Chat.Title, m.Chat.Body
		}
		payload = map[string]any{"support": m.Support, "type": kind, "messageId": m.ID, "conversationId": m.Thread,
			"aps": map[string]any{"alert": map[string]string{"title": title, "body": msg}, "sound": "default", "badge": m.Unread, "thread-id": m.Thread}}
		if m.Silent {
			delete(payload["aps"].(map[string]any), "sound")
		}
		if m.Platform == "tvos" {
			payload["aps"] = map[string]any{"badge": m.Unread}
		}
	}
	body, _ := json.Marshal(payload)
	status, reply, wait, err := s.post(ctx, addr, body, h)
	if err != nil {
		return Result{Code: "CONNECTION_FAILED", Unconfirmed: true}
	}
	if status == 401 || status == 403 {
		s.mu.Lock()
		if s.cache[fp].value == access {
			delete(s.cache, fp)
		}
		s.mu.Unlock()
	}
	var v struct {
		Reason string `json:"reason"`
		Name   string `json:"name"`
		Error  struct {
			Status  string `json:"status"`
			Details []struct {
				Type string `json:"@type"`
				Code string `json:"errorCode"`
			} `json:"details"`
		} `json:"error"`
	}
	_ = json.Unmarshal(reply, &v)
	if status == 200 && (channel != UserFCM || v.Name != "" || (probe && v.Error.Status == "" && string(bytes.TrimSpace(reply)) == "{}")) {
		return Result{Accepted: true, Code: "ACCEPTED"}
	}
	reason := v.Reason
	if channel == UserFCM {
		reason = v.Error.Status
		for _, d := range v.Error.Details {
			if d.Type == "type.googleapis.com/google.firebase.fcm.v1.FcmError" {
				reason = d.Code
			}
		}
	}
	// Transient provider failures must not permanently retire a device,
	// even when the provider includes a conflicting reason in its body.
	if status == 429 {
		return Result{Code: "RATE_LIMITED", RetryAfter: max(60, wait)}
	}
	if status >= 200 && status < 300 {
		return Result{Code: "PROVIDER_REJECTED", Unconfirmed: true}
	}
	if status >= 500 || status < 400 {
		return Result{Code: "PROVIDER_REJECTED", RetryAfter: wait}
	}
	// Store codes only. Vendor error details can echo device identifiers.
	r := Result{Code: "PROVIDER_REJECTED", RetryAfter: wait}
	switch reason {
	case "Unregistered", "BadDeviceToken", "DeviceTokenNotForTopic", "UNREGISTERED":
		r.Code = reason
		r.Retire = (channel == UserFCM && status == 404 && reason == "UNREGISTERED") ||
			(channel != UserFCM && (status == 410 && reason == "Unregistered" || status == 400 && (reason == "BadDeviceToken" || reason == "DeviceTokenNotForTopic")))
		r.Permanent = r.Retire
	case "INVALID_ARGUMENT":
		if status == 400 && channel == UserFCM {
			r.Code = reason
		}
	case "InvalidProviderToken", "ExpiredProviderToken", "TopicDisallowed", "PERMISSION_DENIED", "UNAUTHENTICATED", "SENDER_ID_MISMATCH":
		r.Code = reason
	}
	return r
}
