// Package client implements the official API for device and service identities.
package client

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fastcat.local/platform/api"
	"fastcat.local/platform/network/protocol"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type Client struct {
	EntryDNS       protocol.EntryLookup `json:"-"`
	LiveAssistance bool
	OSVersion      string
	Rules          *RuleCache
	Origins        *Origins
	Version        string
	Build          int64
	Platform       string
	Base           string
	Token          string
	Agent          string
	Key            protocol.Signer
	HTTP           *http.Client
}

func (c Client) Request(ctx context.Context, method, path string, input any) (*http.Request, error) {
	u, e := url.Parse(c.Base)
	if e != nil || u.User != nil || u.Host == "" || u.RawQuery != "" || u.Fragment != "" ||
		(u.Scheme != "https" && !(u.Scheme == "http" && net.ParseIP(u.Hostname()).IsLoopback())) ||
		!strings.HasPrefix(path, "/v1/") || strings.ContainsAny(path, "?#") {
		return nil, errors.New("invalid API endpoint")
	}
	var body []byte
	if input != nil {
		body, e = json.Marshal(input)
		if e != nil {
			return nil, e
		}
	}
	req, e := http.NewRequestWithContext(ctx, method, strings.TrimSuffix(c.Base, "/")+path, bytes.NewReader(body))
	if e != nil {
		return nil, e
	}
	req.Header.Set("Content-Type", "application/json")
	if c.LiveAssistance && (path == "/v1/support/status" || path == "/v1/support/messages" || path == "/v1/support/send") {
		req.Header.Set("X-FCP-Assist", "1")
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	if c.Agent != "" {
		req.Header.Set("X-FCP-Agent", c.Agent)
	}
	if (path == "/v1/client/network" || path == "/v1/client/overview") && c.Rules != nil {
		req.Header.Set("X-FCP-Rules", "1")
		v := c.Rules.Status()
		req.Header.Set("X-FCP-Rule-State", fmt.Sprintf("%d/%s", v.Revision, v.State))
	}
	if c.Platform != "" {
		req.Header.Set("X-FCP-Platform", c.Platform)
	}
	if path == "/v1/support/send" && c.Version != "" {
		req.Header.Set("X-FCP-Version", c.Version)
	}
	if c.Token != "" && c.Agent == "" && c.Platform != "" && c.OSVersion != "" {
		req.Header.Set("X-FCP-OS-Version", c.OSVersion)
	}
	if (path == "/v1/account/notifications/sync" || c.Token != "" && c.Platform != "" && c.Agent == "") && c.Version != "" && c.Build > 0 {
		req.Header.Set("X-FCP-Version", c.Version)
		req.Header.Set("X-FCP-Build", fmt.Sprint(c.Build))
	}
	if c.Key != nil {
		var b [16]byte
		rand.Read(b[:])
		nonce := fmt.Sprintf("%d.%s", time.Now().Unix(), hex.EncodeToString(b[:]))
		signature, err := c.Key.Sign(api.Proof(method, req.URL.EscapedPath(), c.Token, nonce, body))
		if err != nil {
			return nil, err
		}
		req.Header.Set("X-FCP-Nonce", nonce)
		req.Header.Set("X-FCP-Proof", base64.RawURLEncoding.EncodeToString(signature))
	}
	return req, nil
}
func (c Client) Do(ctx context.Context, method, path string, input, out any) error {
	return c.do(ctx, method, path, input, out, "")
}

var notModified = errors.New("network not modified")

// NetworkIfChanged uses an authenticated conditional GET. A version is a
// digest of the per-device response, not the revision of the OSS document.
func (c Client) NetworkIfChanged(ctx context.Context, previous string) (api.Network, bool, error) {
	if raw, e := hex.DecodeString(previous); e != nil || len(raw) != 32 {
		previous = ""
	}
	var n api.Network
	err := c.do(ctx, "GET", "/v1/client/network", nil, &n, previous)
	if errors.Is(err, notModified) {
		c.Rules.Poll(c, nil, false)
		return api.Network{}, false, nil
	}
	if err != nil {
		return api.Network{}, false, err
	}
	if raw, e := hex.DecodeString(n.Version); e != nil || len(raw) != 32 || n.Lines == nil {
		return api.Network{}, false, errors.New("incomplete network response")
	}
	if !validRouting(n) {
		return api.Network{}, false, errors.New("invalid client routing")
	}
	c.Rules.Poll(c, n.Library, false)
	return n, n.Version != previous, nil
}

// AgentConfig accepts full responses from older panels and reuses only
// the live service's last applied deployment on a matching 304.
func (c Client) AgentConfig(ctx context.Context, cached api.Deployment) (api.Deployment, error) {
	version := ""
	if cached.Agent == c.Agent && c.Agent != "" && cached.Revision > 0 && len(cached.Spec) > 0 {
		version = cached.ConfigVersion()
	}
	var d api.Deployment
	err := c.do(ctx, "GET", "/v1/agent/config", nil, &d, version)
	if errors.Is(err, notModified) {
		cached.DevicePresence = d.DevicePresence
		return cached, nil
	}
	return d, err
}

func (c Client) do(ctx context.Context, method, path string, input, out any, version string) error {
	if c.Origins != nil {
		return c.withOrigins(ctx, method, path, input, out, version)
	}
	return c.single(ctx, method, path, input, out, version)
}
func (c Client) single(ctx context.Context, method, path string, input, out any, version string) error {
	r, e := c.Request(ctx, method, path, input)
	if e != nil {
		return e
	}
	if version != "" {
		r.Header.Set("If-None-Match", `"`+version+`"`)
	}
	transport := http.Client{Timeout: 10 * time.Second}
	if c.HTTP != nil {
		transport = *c.HTTP
	}
	transport.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, e := transport.Do(r)
	if e != nil {
		if c.Origins != nil {
			return originError{e}
		}
		return e
	}
	defer resp.Body.Close()
	if c.Origins != nil && resp.StatusCode >= 502 && resp.StatusCode <= 504 {
		return originError{fmt.Errorf("HTTP %d", resp.StatusCode)}
	}
	if cfg, ok := out.(*api.Deployment); ok && path == "/v1/agent/config" {
		cfg.DevicePresence = resp.Header.Get("X-FCP-Device-Presence") == "1"
	}
	if resp.StatusCode == http.StatusNotModified && version != "" && resp.Header.Get("ETag") == r.Header.Get("If-None-Match") {
		return notModified
	}
	dec := json.NewDecoder(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var err api.Error
		if dec.Decode(&err) == nil && err.Code != "" {
			return err
		}
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	if out == nil {
		_, e = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		return e
	}
	if file, ok := out.(*ruleBytes); ok {
		file.b, e = io.ReadAll(io.LimitReader(resp.Body, int64(file.limit)+1))
		return e
	}
	return dec.Decode(out)
}
func (c *Client) Login(ctx context.Context, email, password, name string) (api.Session, error) {
	var session api.Session
	if c.Key == nil {
		return session, errors.New("no signing identity")
	}
	der, e := c.Key.PublicKey()
	if e != nil {
		return session, e
	}
	login := *c
	login.Token = ""
	e = login.Do(ctx, "POST", "/v1/auth/login", api.Login{Email: email, Password: password, Name: name, Public: der}, &session)
	if e == nil {
		c.Token = session.Token
	}
	return session, e
}
func (c Client) Grant(ctx context.Context, line string) (api.Grant, error) {
	var g api.Grant
	e := c.Do(ctx, "POST", "/v1/client/grants", api.RequestGrant{Line: line}, &g)
	return g, e
}

func validRouting(n api.Network) bool {
	if n.Routing == nil {
		return n.RoutingDigest == ""
	}
	return n.Routing.Valid() && n.Routing.Digest() == n.RoutingDigest
}
