package control_test

import (
	"bytes"
	"encoding/json"
	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/control"
	"testing"
	"time"
)

func TestWebsite(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	web := f.device(t)
	var v control.Summary
	must(t, f.admin.Do(ctx, "GET", "/v1/admin/summary", nil, &v))
	expect(t, v.Accounts == 1 && v.Active == 1 && v.Devices == 0, "summary")
	var products []struct {
		api.CatalogItem
		Users  int64 `json:"users"`
		Active int64 `json:"active_users"`
	}
	must(t, f.admin.Do(ctx, "GET", "/v1/admin/catalog", nil, &products))
	expect(t, len(products) > 0 && products[0].Plan != "", "inventory")
	var active, total int64
	for _, p := range products {
		active += p.Active
		total += p.Users
	}
	expect(t, active == 1 && total == 1, "plan user counts")
	var doc json.RawMessage
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/lookup", map[string]string{"email": mail}, &doc))
	expect(t, !bytes.Contains(doc, []byte("secret")) && !bytes.Contains(doc, []byte("public_key")), "credential in lookup")
	pub, e := web.Key.PublicKey()
	must(t, e)
	var session api.Session
	must(t, web.Do(ctx, "POST", "/v1/auth/web", api.Login{Email: mail, Password: pass, Name: "Browser", Public: pub}, &session))
	web.Token = session.Token
	must(t, web.Do(ctx, "GET", "/v1/web/overview", nil, &doc))
	expect(t, bytes.Contains(doc, []byte("account")) && !bytes.Contains(doc, []byte("network")) && !bytes.Contains(doc, []byte("address")), "web scope leaked connection")
	for _, path := range []string{"admin/summary", "admin/catalog", "client/overview", "client/network"} {
		expect(t, web.Do(ctx, "GET", "/v1/"+path, nil, nil) != nil, "unexpected access %s", path)
	}
	must(t, web.Do(ctx, "POST", "/v1/auth/logout", api.Result{}, nil))
	expect(t, web.Do(ctx, "GET", "/v1/web/overview", nil, nil) != nil, "web session reused after logout")
}
