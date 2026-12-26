package control_test

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/authority"
	"fastcat.local/platform/internal/operations"
	"fastcat.local/platform/sdk/remote"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestPublication(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t, time.Minute)
	publisher, _ := f.staffAccount(t, "publish", "publisher")
	ops, _ := f.staffAccount(t, "ops", "ops")
	var r api.Registry
	must(t, publisher.Do(ctx, "GET", "/v1/admin/releases", nil, &r))
	expect(t, !r.Enabled, "enabled without trust root")
	pub, key, e := ed25519.GenerateKey(rand.Reader)
	must(t, e)
	b := remote.Bootstrap{URLs: []string{f.server.URL + "/oss/fastcat.json"}, Deployment: "release-lab", PublicKey: f.svc.Key.Public().(ed25519.PublicKey), Minimum: 3}
	expect(t, f.svc.ConfigurePublic(b) != nil, "reused grant signing key")
	b.PublicKey = pub
	f.svc.CA, e = authority.New(key.Seed())
	must(t, e)
	expect(t, f.svc.ConfigurePublic(b) != nil, "reused fleet CA")
	f.svc.CA = nil
	f.svc.PaymentKey = key.Seed()
	expect(t, f.svc.ConfigurePublic(b) != nil, "public signer reused for payments")
	f.svc.PaymentKey = pub
	expect(t, f.svc.ConfigurePublic(b) != nil, "payment key leaked as public key")
	f.svc.PaymentKey = nil
	must(t, f.svc.ConfigurePublic(b))
	v := remote.Release{Platform: "windows", Version: "0.1.0", Build: 2, Rollout: 700, Artifacts: []remote.Artifact{{Arch: "arm64", Format: "exe", Size: 321, SHA256: strings.Repeat("8", 64), URL: "https://files.example.invalid/win.exe"}}}
	now := time.Now()
	d := remote.Document{Format: remote.Format, Revision: 3, Deployment: b.Deployment, Issued: now.Unix(), Expires: now.Add(time.Hour).Unix(), Sites: []string{f.server.URL}, API: f.server.URL, Terms: f.server.URL + "/terms", Privacy: f.server.URL + "/privacy", Features: remote.Features{Latency: "number", Registration: true}, Releases: []remote.Release{v}}
	prepare := func(base int64, doc remote.Document) api.PublishConfig {
		data, e := remote.Sign(doc, key)
		must(t, e)
		return api.PublishConfig{Previous: base, Digest: doc.Digest(), Document: string(data)}
	}
	send := func(in api.PublishConfig) error { return publisher.Do(ctx, "POST", "/v1/admin/releases", in, nil) }
	fetch := func(etag string, status int, content string) string {
		req, e := http.NewRequestWithContext(ctx, "GET", b.URLs[0], nil)
		must(t, e)
		if etag != "" {
			req.Header.Set("If-None-Match", etag)
		}
		res, e := f.server.Client().Do(req)
		must(t, e)
		defer res.Body.Close()
		raw, e := io.ReadAll(res.Body)
		must(t, e)
		expect(t, res.StatusCode == status, "OSS returned %d want %d", res.StatusCode, status)
		if status == 200 || status == 304 {
			expect(t, bytes.Equal(raw, []byte(content)), "wrong object served")
		}
		return res.Header.Get("ETag")
	}
	req := prepare(0, d)
	expect(t, errors.Is(ops.Do(ctx, "POST", "/v1/admin/releases", req, nil), api.Error{Code: "forbidden"}), "cross-role release")
	altered := req
	altered.Document = strings.Replace(req.Document, "number", "icon", 1)
	expect(t, errors.Is(send(altered), api.Error{Code: "untrusted_publication"}), "unsigned edit published")
	altered = req
	altered.Digest = ""
	expect(t, errors.Is(send(altered), api.Error{Code: "conflict"}), "no digests")
	var review api.Publication
	must(t, publisher.Do(ctx, "POST", "/v1/admin/releases/preview", altered, &review))
	expect(t, review.Digest == req.Digest && review.Published == 0 && review.Releases[0].Build == 2, "preview")
	fetch("", 503, "")
	must(t, send(req))
	var copy api.Publication
	must(t, publisher.Do(ctx, "POST", "/v1/admin/releases/compare", map[string]string{"document": req.Document}, &copy))
	expect(t, copy.Revision == d.Revision && copy.Digest == req.Digest, "mirror not compared")
	expect(t, publisher.Do(ctx, "POST", "/v1/admin/releases/compare", map[string]string{"document": req.Document + "bad"}, nil) != nil, "invalid mirror passed")
	must(t, send(req))
	w := operations.Worker{DB: f.db}
	must(t, w.Observe(ctx, now.Unix()))
	var expiring int
	must(t, f.db.QueryRow(ctx, "SELECT count(*) FROM operation_alerts WHERE kind='configuration' AND level='warning' AND resolved=0").Scan(&expiring))
	expect(t, expiring == 1, "no release expiration warning")
	tag := fetch("", 200, req.Document)
	expect(t, tag != "", "no etag")
	fetch(tag, 304, "")
	loader := remote.Loader{Bootstrap: b}
	must(t, loader.Refresh(ctx, f.server.Client().Transport, time.Now()))
	d.Revision = 4
	d.Releases[0].Artifacts[0].Size = 999
	expect(t, errors.Is(send(prepare(3, d)), api.Error{Code: "immutable_build"}), "replacement of artifact")
	d.Releases[0].Artifacts[0].Size = 321
	d.Features.Latency = "icon"
	d.Releases[0].Rollout = 10000
	a := prepare(3, d)
	d.Revision = 5
	b2 := prepare(3, d)
	out := make(chan error, 2)
	for _, v := range []api.PublishConfig{a, b2} {
		go func() { out <- send(v) }()
	}
	e1, e2 := <-out, <-out
	expect(t, e1 == nil && errors.Is(e2, api.Error{Code: "conflict"}) || e2 == nil && errors.Is(e1, api.Error{Code: "conflict"}), "parallel publications %v %v", e1, e2)
	must(t, loader.Refresh(ctx, f.server.Client().Transport, time.Now()))
	expect(t, loader.Last.Features.Latency == "icon" && loader.Last.Releases[0].Rollout == 10000, "update not visible")
	expect(t, send(req) != nil, "stale release replaced new")
	must(t, publisher.Do(ctx, "GET", "/v1/admin/releases", nil, &r))
	expect(t, r.Serving && len(r.Entries) == 2 && r.Current == loader.Last.Revision, "wrong history")
	_, e = f.db.Exec(ctx, "UPDATE release_history SET raw='{}'::bytea WHERE revision=$1", r.Current)
	must(t, e)
	fetch("", 503, "")
	var log []api.Audit
	must(t, f.admin.Do(ctx, "GET", "/v1/admin/audit", nil, &log))
	ok := false
	for _, item := range log {
		if item.Target == strconv.FormatInt(r.Current, 10) && item.Outcome == "ok" && item.Action == "POST /v1/admin/releases" {
			ok = true
		}
	}
	expect(t, ok, "missing audit")
	t.Log("signature required, public origin verified, concurrent revision fenced, corrupted object suppressed")
}
