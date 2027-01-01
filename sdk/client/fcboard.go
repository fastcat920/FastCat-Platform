package client

import (
	"context"
	"encoding/hex"
	"net/url"
	"strings"
	"time"

	"fastcat.local/platform/api"
)

// ExchangeFCBoard is an explicit, first-party upgrade action. Send the
// credential only to the verified primary, never to an alternate on timeout.
// Neither the request nor the legacy bearer is persisted by the SDK.
func (c *Client) ExchangeFCBoard(ctx context.Context, credential, name string) (api.Session, error) {
	denied := api.Error{Code: "unauthorized"}
	u, e := url.Parse(c.Base)
	if c.Key == nil || c.Token != "" || c.Agent != "" || e != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		u.RawQuery != "" || u.Fragment != "" || u.Path != "" {
		return api.Session{}, denied
	}
	if len(credential) > 4096 {
		return api.Session{}, denied
	}
	if len(credential) > 7 && strings.EqualFold(credential[:7], "Bearer ") {
		credential = credential[7:]
	}
	if len(credential) < 32 || strings.HasPrefix(credential, "sub_") || strings.Contains(credential, "://") {
		return api.Session{}, denied
	}
	for _, b := range []byte(credential) {
		if b < 33 || b > 126 {
			return api.Session{}, denied
		}
	}
	pub, e := c.Key.PublicKey()
	if e != nil {
		return api.Session{}, e
	}
	single := *c
	single.Origins = nil
	var session api.Session
	err := single.Do(ctx, "POST", "/v1/auth/fcboard/exchange", map[string]any{"credential": credential, "public_key": pub, "name": name}, &session)
	if err != nil {
		return api.Session{}, err
	}
	for _, k := range []string{session.Token, session.Device} {
		if len(k) != 48 {
			return api.Session{}, denied
		}
		if _, err := hex.DecodeString(k); err != nil {
			return api.Session{}, denied
		}
	}
	if session.Expires <= time.Now().Unix() || session.Token == credential {
		return api.Session{}, denied
	}
	c.Token = session.Token
	return session, nil
}
