//go:build web

package control_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"fastcat.local/platform/api"
	webui "fastcat.local/platform/apps/web"
	"fastcat.local/platform/internal/entry"
	"fastcat.local/platform/network/service"
	"fastcat.local/platform/sdk/client"
	"fastcat.local/platform/sdk/remote"
)

// A real HTTPS origin per surface. The agents, browser and native device
// must reach their own endpoints without access to the private staff listener.
func TestSplitBrowser(t *testing.T) {
	if os.Getenv("FCP_SPLIT_BROWSER") != "1" {
		t.Skip("use tools/test-web.sh")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	f := machineLab(t)
	f.staffAccount(t, "network", "ops")
	proxy, e := entry.Proxy(f.server.URL, f.server.Client().Transport)
	must(t, e)
	ui := http.NewServeMux()
	webui.Register(ui)
	script, e := os.ReadFile("../../deploy/node-install.sh")
	must(t, e)
	mux := f.server.Config.Handler.(*http.ServeMux)
	mux.HandleFunc("GET /agent-dist/install.sh", func(w http.ResponseWriter, _ *http.Request) { w.Write(script) })
	mux.HandleFunc("GET /agent-dist/managed/sha256", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, api.Hash(script)) })
	servers := map[string]*httptest.Server{}
	links := map[string]string{}
	for _, surface := range []string{"website", "member", "admin", "api", "agent", "payment"} {
		server := httptest.NewUnstartedServer(nil)
		t.Cleanup(server.Close)
		link := "https://" + server.Listener.Addr().String()
		h, e := entry.Handler(map[string]string{surface: link}, ui, proxy)
		must(t, e)
		server.Config.Handler = h
		server.StartTLS()
		servers[surface] = server
		links[surface] = server.URL
	}
	private := f.admin
	private.Base = links["admin"]
	private.HTTP = servers["admin"].Client()
	must(t, private.Do(ctx, "POST", "/v1/admin/settings", map[string]any{"revision": 1, "urls": links}, nil))
	for name, srv := range servers {
		if name == "admin" {
			continue
		}
		res, e := srv.Client().Get(srv.URL + "/v1/admin/me")
		must(t, e)
		res.Body.Close()
		expect(t, res.StatusCode == 404, "admin exposed by %s", name)
	}
	node := servers["agent"]
	res, e := node.Client().Get(node.URL + "/agent-dist/install.sh")
	must(t, e)
	body, e := io.ReadAll(res.Body)
	res.Body.Close()
	must(t, e)
	expect(t, res.StatusCode == 200 && api.Hash(body) == api.Hash(script), "invalid installer")
	var ticket api.MachineTicket
	must(t, private.Do(ctx, "POST", "/v1/admin/machines/invite", api.MachineInput{ID: "separate", Name: "外部落地", Address: "test.example.invalid", Region: "DE"}, &ticket))
	dir := t.TempDir()
	must(t, service.Bind(ctx, client.Client{Base: node.URL, HTTP: node.Client()}, dir, ticket.Token))
	c, e := service.Load(dir)
	must(t, e)
	h, e := c.Runtime(dir, node.Client())
	must(t, e)
	m := &service.Machine{Host: h}
	defer m.Close()
	must(t, m.Sync(ctx))
	var list []api.Machine
	must(t, private.Do(ctx, "GET", "/v1/admin/machines", nil, &list))
	online := false
	for _, host := range list {
		if host.ID == ticket.ID && host.Online {
			online = true
		}
	}
	expect(t, online, "separate agent heartbeat missing")

	pub, key, e := ed25519.GenerateKey(rand.Reader)
	must(t, e)
	b := remote.Bootstrap{URLs: []string{links["api"] + "/oss/fastcat.json"}, Deployment: "split-lab", PublicKey: pub, Minimum: 1}
	must(t, f.svc.ConfigurePublic(b))
	d := remote.Document{Format: remote.Format, Deployment: b.Deployment, Revision: 1, Issued: time.Now().Unix(), Expires: time.Now().Add(time.Hour).Unix(), Sites: []string{links["website"]}, API: links["api"], Terms: links["website"] + "/terms", Privacy: links["website"] + "/privacy", Features: remote.Features{Latency: "icon"}, Releases: []remote.Release{{Platform: "android", Version: "3.6.8", Build: 16, Rollout: 10000, Artifacts: []remote.Artifact{{URL: "https://files.example.invalid/client.apk", Format: "apk", Arch: "arm64", Size: 4, SHA256: api.Hash([]byte("test"))}}}}}
	raw, e := remote.Sign(d, key)
	must(t, e)
	must(t, private.Do(ctx, "POST", "/v1/admin/releases", api.PublishConfig{Document: string(raw), Digest: d.Digest()}, nil))
	must(t, f.svc.VerifyDownloads(ctx, webFiles(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, ContentLength: 4, Body: io.NopCloser(strings.NewReader("test"))}, nil
	})))
	res, e = servers["api"].Client().Get(b.URLs[0])
	must(t, e)
	raw, e = io.ReadAll(res.Body)
	res.Body.Close()
	must(t, e)
	_, e = b.Verify(raw, time.Now())
	must(t, e)

	cfg := map[string]any{"pid": "1024", "url": "https://checkout.example.invalid/pay/submit.php", "key": "local-test-only", "origin": links["api"], "enabled": true, "revision": 0}
	must(t, private.Do(ctx, "POST", "/v1/admin/epay", cfg, nil))
	user := f.device(t)
	user.Base = links["api"]
	user.HTTP = servers["api"].Client()
	_, e = user.Login(ctx, mail, pass, "native")
	must(t, e)
	cart := api.Cart{Action: "deposit", Amount: 1234}
	var q api.Quote
	var order api.Order
	must(t, user.Do(ctx, "POST", "/v1/store/quote", cart, &q))
	must(t, user.Do(ctx, "POST", "/v1/orders", api.Checkout{Key: "split-topup", Cart: cart, Expected: q.Version, Expires: q.ValidUntil}, &order))
	must(t, user.Do(ctx, "POST", "/v1/orders/"+order.ID+"/pay", struct{}{}, &order))
	// httptest gives all six listeners the same test certificate.
	// Restrict Chrome to its public key, without ignoring general TLS errors.
	pin := sha256.Sum256(node.Certificate().RawSubjectPublicKeyInfo)
	for _, srv := range servers {
		expect(t, sha256.Sum256(srv.Certificate().RawSubjectPublicKeyInfo) == pin, "unexpected lab certificate")
	}
	js, e := json.Marshal(map[string]any{"pin": base64.StdEncoding.EncodeToString(pin[:]), "links": links, "email": mail, "password": pass, "pay": order.CheckoutURL, "number": order.Number})
	must(t, e)
	cmd := exec.CommandContext(ctx, "node", "test/split.mjs")
	cmd.Dir = "../../apps/web"
	cmd.Stdin = strings.NewReader(string(js))
	output, e := cmd.CombinedOutput()
	t.Log(string(output))
	must(t, e)
	var account api.Account
	must(t, user.Do(ctx, "GET", "/v1/account", nil, &account))
	var devices []api.Device
	must(t, user.Do(ctx, "GET", "/v1/devices", nil, &devices))
	expect(t, len(devices) == 1, "browser occupied a native device")
	var after api.Order
	must(t, user.Do(ctx, "GET", "/v1/orders/"+order.ID, nil, &after))
	expect(t, after.State == "pending", "payment changed on navigation")
}
