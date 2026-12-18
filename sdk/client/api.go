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
	Base  string
	Token string
	Agent string
	Key   protocol.Signer
	HTTP  *http.Client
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
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	if c.Agent != "" {
		req.Header.Set("X-FCP-Agent", c.Agent)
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
	r, e := c.Request(ctx, method, path, input)
	if e != nil {
		return e
	}
	transport := http.Client{Timeout: 10 * time.Second}
	if c.HTTP != nil {
		transport = *c.HTTP
	}
	transport.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, e := transport.Do(r)
	if e != nil {
		return e
	}
	defer resp.Body.Close()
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
