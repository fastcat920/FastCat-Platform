package control_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fastcat.local/platform/internal/control"
	"fastcat.local/platform/sdk/remote"
	"testing"
	"time"
)

func TestPanelBootstrap(t *testing.T) {
	f := newFixture(t, time.Minute)
	m, _ := f.staffAccount(t, "bootstraptest", "manager")
	ctx := t.Context()
	const path = "/v1/admin/releases/bootstrap"
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	b := remote.Bootstrap{Deployment: "new-site", URLs: []string{"https://new.example.org/oss/fastcat.json"}, PublicKey: pub, Minimum: 1}
	raw, _ := json.Marshal(map[string]any{"oss": b})
	var out struct {
		Imported bool `json:"imported"`
	}
	post := func(doc string) error { return m.Do(ctx, "POST", path, map[string]string{"document": doc}, &out) }
	expect(t, post(string(raw)) != nil, "manual site replaced")
	f.svc.BootstrapSetup = true
	publisher, _ := f.staffAccount(t, "limited", "publisher")
	expect(t, publisher.Do(ctx, "POST", path, map[string]string{"document": string(raw)}, &out) != nil, "publisher changed trust root")
	_, err := f.db.Exec(ctx, "INSERT INTO release_history(deployment,revision,digest,raw,actor,summary) VALUES('prior',1,'test','{}','test','{}')")
	must(t, err)
	expect(t, post(string(raw)) != nil, "existing publication ignored")
	_, err = f.db.Exec(ctx, "DELETE FROM release_history WHERE deployment='prior'")
	must(t, err)
	expect(t, post(`{"seed":"no"}`) != nil, "private material accepted")
	must(t, post(string(raw)))
	expect(t, out.Imported && post(string(raw)) != nil, "second import")
	var got struct {
		Document string `json:"document"`
		Can      bool   `json:"can_import"`
	}
	must(t, m.Do(ctx, "GET", path, nil, &got))
	var file struct {
		OSS remote.Bootstrap `json:"oss"`
	}
	must(t, remote.Decode([]byte(got.Document), &file))
	expect(t, !got.Can && string(file.OSS.PublicKey) == string(pub), "export")
	restart := &control.Server{DB: f.svc.DB, Key: f.svc.Key}
	must(t, restart.RestoreBootstrap(ctx))
	expect(t, restart.ConfigurePublic(b) != nil, "restart lost import")
}
