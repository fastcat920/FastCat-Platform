//go:build fcplab

package rehearsal

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/client"
	"fastcat.local/platform/sdk/remote"
)

// Only the throwaway stack created by tools/test-stack.sh has this name
// and an independent matching public root under build/stack.
func TestPrivateStack(t *testing.T) {
	name := os.Getenv("FCP_TEST_STACK")
	if !regexp.MustCompile("^trial[a-f0-9]{12}$").MatchString(name) {
		t.Skip("use tools/test-stack.sh")
	}
	t.Chdir("../..")
	ctx := t.Context()
	dir := filepath.Join(".local", "stacks", name)
	keys := filepath.Join("build", "stack", "key-"+name)
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	read := func(path string) []byte { t.Helper(); data, e := os.ReadFile(path); must(e); return data }
	var cfg struct {
		OSS remote.Bootstrap `json:"oss"`
	}
	must(remote.Decode(read(filepath.Join(dir, "bootstrap.json")), &cfg))
	if cfg.OSS.Deployment != name || len(cfg.OSS.URLs) != 1 || cfg.OSS.URLs[0] != "https://config.example.invalid/oss/fastcat.json" {
		t.Fatal("not a throwaway installation")
	}
	raw := read(filepath.Join(keys, "public.json"))
	doc, e := cfg.OSS.Verify(raw, time.Now())
	must(e)
	var token string
	for _, s := range strings.Split(string(read(filepath.Join(dir, "api.env"))), "\n") {
		if v, ok := strings.CutPrefix(s, "FCP_ADMIN="); ok {
			token = v
		}
	}
	if len(token) != 64 {
		t.Fatal("expected fresh installation")
	}
	port, e := strconv.ParseUint(strings.TrimSpace(string(read(filepath.Join(dir, "port")))), 10, 16)
	must(e)
	httpClient := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	initial := client.Client{Base: "http://127.0.0.1:" + strconv.Itoa(int(port)), HTTP: httpClient, Token: token}
	get := func(path string, status int, tag string) ([]byte, string) {
		t.Helper()
		r, e := http.NewRequestWithContext(ctx, "GET", initial.Base+path, nil)
		must(e)
		if tag != "" {
			r.Header.Set("If-None-Match", tag)
		}
		response, e := httpClient.Do(r)
		must(e)
		defer response.Body.Close()
		if response.StatusCode != status {
			t.Fatalf("%s unexpected status %d", path, response.StatusCode)
		}
		data, e := io.ReadAll(io.LimitReader(response.Body, 512<<10))
		must(e)
		return data, response.Header.Get("ETag")
	}
	if data, _ := get("/", 200, ""); !bytes.Contains(data, []byte("/assets/")) {
		t.Fatal("web assets missing")
	}
	get("/v1/ready", 204, "")
	get("/oss/fastcat.json", 503, "")
	pw := make([]byte, 24)
	_, e = rand.Read(pw)
	must(e)
	user := api.StaffWrite{Name: "Local", Email: "only@example.invalid", Password: hex.EncodeToString(pw), Role: "manager"}
	must(initial.Do(ctx, "POST", "/v1/admin/staff", user, nil))
	private, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	must(e)
	local := client.Client{Base: initial.Base, HTTP: httpClient, Key: key{private}}
	public, e := local.Key.PublicKey()
	must(e)
	var result api.StaffAuth
	must(local.Do(ctx, "POST", "/v1/staff/login", api.Login{Name: "safety", Email: user.Email, Password: user.Password, Public: public}, &result))
	local.Token = result.Token
	must(local.Do(ctx, "GET", "/v1/admin/me", nil, nil))
	t.Log("new installation, named manager authenticated")
	run := func(op string) {
		t.Helper()
		cmd := exec.CommandContext(ctx, "bash", "tools/stack.sh", op, name)
		cmd.Stdout = io.Discard
		cmd.Stderr = os.Stderr
		must(cmd.Run())
	}
	run("retire-bootstrap")
	if initial.Do(ctx, "GET", "/v1/admin/me", nil, nil) == nil {
		t.Fatal("bootstrap still usable")
	}
	must(local.Do(ctx, "GET", "/v1/admin/me", nil, nil))
	next := api.PublishConfig{Document: string(raw)}
	// After bootstrap retirement, operations still work from a signed CLI.
	for _, role := range []string{"ops", "support"} {
		_, e = rand.Read(pw)
		must(e)
		staff := api.StaffWrite{Name: role, Email: role + "@example.invalid", Password: hex.EncodeToString(pw), Role: role}
		must(local.Do(ctx, "POST", "/v1/admin/staff", staff, nil))
		command := func(args ...string) (string, error) {
			cmd := exec.CommandContext(ctx, filepath.Join(keys, "fastcat"), args...)
			cmd.Env = []string{"FCP_STAFF=" + staff.Email, "FCP_API=" + initial.Base}
			cmd.Stdin = strings.NewReader(staff.Password + "\n")
			b, e := cmd.CombinedOutput()
			if bytes.Contains(b, []byte(staff.Password)) {
				t.Fatal("secret in CLI output")
			}
			return strings.TrimSpace(string(b)), e
		}
		resp, err := command("fleet")
		if role == "support" {
			if err == nil || resp != "forbidden" {
				t.Fatal("unexpected support access to fleet", err)
			}
			continue
		}
		must(err)
		if resp != "[]" && resp != "null" {
			t.Fatal("unexpected fleet")
		}
		token, err := command("invite", "-id", "first-exit", "-role", "exit")
		must(err)
		if len(token) < 32 || strings.ContainsAny(token, " \r\n") {
			t.Fatal("unexpected invitation response")
		}
	}
	t.Log("operator invitation accepted, support CLI denied")
	var preview api.Publication
	must(local.Do(ctx, "POST", "/v1/admin/releases/preview", next, &preview))
	if preview.Digest != doc.Digest() {
		t.Fatal("review differs from device-visible content")
	}
	next.Digest = preview.Digest
	for range 2 {
		must(local.Do(ctx, "POST", "/v1/admin/releases", next, nil))
	}
	before, etag := get("/oss/fastcat.json", 200, "")
	if !bytes.Equal(raw, before) || etag == "" {
		t.Fatal("content replaced")
	}
	get("/oss/fastcat.json", 304, etag)
	t.Log("bootstrap disabled, signed revision accepted, identical publish is idempotent")
	run("down")
	run("up")
	after, tag := get("/oss/fastcat.json", 200, "")
	if !bytes.Equal(before, after) || etag != tag {
		t.Fatal("publication changed after cold start")
	}
	var registry api.Registry
	must(local.Do(ctx, "GET", "/v1/admin/releases", nil, &registry))
	if !registry.Serving || registry.Current != doc.Revision || len(registry.Entries) != 1 {
		t.Fatal("publication history after restart")
	}
	t.Log("containers recreated, named login and exact signed OSS content preserved")
}
