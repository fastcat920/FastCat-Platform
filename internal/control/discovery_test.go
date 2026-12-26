package control_test

import (
	"crypto/ed25519"
	"encoding/base64"
	"fastcat.local/platform/internal/clouddesk"
	"fastcat.local/platform/sdk/remote"
	"net/http"
	"os"
	"testing"
	"time"
)

type unreachableMirror struct{}

func (unreachableMirror) RoundTrip(*http.Request) (*http.Response, error) { return nil, os.ErrNotExist }
func TestDiscoveryPublication(t *testing.T) {
	mockCloud(t)
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	pub, key, _ := ed25519.GenerateKey(nil)
	file := t.TempDir() + "/seed"
	must(t, os.WriteFile(file, []byte(base64.StdEncoding.EncodeToString(key.Seed())), 0600))
	url := f.server.URL + "/oss/fastcat-v2.json"
	b := remote.Bootstrap{URLs: []string{url}, Deployment: "discovery-test", PublicKey: pub, Minimum: 1}
	must(t, f.svc.ConfigureDiscovery(b, file))
	f.svc.ReleaseTransport = f.server.Client().Transport
	type obj = map[string]any
	expect(t, !clouddesk.Allowed("system.discovery"), "exposed")
	must(t, f.admin.Do(ctx, "POST", cloudDesk+"account-save", obj{"provider": "aliyun", "name": "test", "key": "mock-id", "secret": "mock-secret"}, nil))
	must(t, f.admin.Do(ctx, "POST", cloudDesk+"target-save", obj{"account_id": 1, "name": "test", "region": "cn-hangzhou", "bucket": "bucket-one", "key": "fastcat-v2.json", "url": url}, nil))
	const path = "/v1/admin/discovery"
	var view struct {
		Pending *struct{ ID int64 }
		Targets []struct{ Stamp string }
		States  []struct{ Status string }
	}
	must(t, f.admin.Do(ctx, "GET", path, nil, &view))
	expect(t, len(view.Targets) == 1, "missing target")
	input := obj{"apis": []string{f.server.URL, "https://backup.example.org"}, "targets": []string{view.Targets[0].Stamp}}
	input["action"] = "save"
	must(t, f.admin.Do(ctx, "POST", path, input, nil))
	noticeCount(t, f, "SELECT count(*) FROM discovery_history", 0)
	noticeCount(t, f, "SELECT count(*) FROM discovery_delivery", 0)
	expect(t, f.admin.Do(ctx, "POST", path, input, nil) != nil, "stale draft")
	must(t, f.admin.Do(ctx, "GET", path, nil, &view))
	expect(t, view.Pending != nil, "missing draft")
	input["draftID"] = view.Pending.ID
	input["action"] = "publish"
	input["apis"] = []string{f.server.URL}
	expect(t, f.admin.Do(ctx, "POST", path, input, nil) != nil, "modified draft")
	input["apis"] = []string{f.server.URL, "https://backup.example.org"}
	must(t, f.admin.Do(ctx, "POST", path, input, nil))
	noticeCount(t, f, "SELECT count(*) FROM discovery_drafts", 0)
	delete(input, "draftID")
	delete(input, "action")
	expect(t, f.admin.Do(ctx, "POST", path, input, nil) != nil, "stale")
	must(t, f.svc.SyncDiscovery(ctx))
	must(t, f.admin.Do(ctx, "GET", path, nil, &view))
	if len(view.States) != 1 || view.States[0].Status != "verified" {
		t.Fatalf("status %v", view.States)
	}
	l := remote.Loader{Bootstrap: b}
	must(t, l.Refresh(ctx, f.server.Client().Transport, time.Now()))
	expect(t, len(l.Last.APIs) == 2 && l.Last.Revision == 1, "mirror")
	f.svc.ReleaseTransport = unreachableMirror{}
	for i := 0; i < 2; i++ {
		must(t, f.admin.Do(ctx, "POST", path, obj{"previous": 1, "retry": true}, nil))
		must(t, f.svc.SyncDiscovery(ctx))
	}
	noticeCount(t, f, "SELECT count(*) FROM notification_events WHERE kind='discovery.alert'", 1)
	f.svc.ReleaseTransport = f.server.Client().Transport
	expiring, e := remote.SignDiscovery(b.Deployment, 1, time.Now().Add(-25*24*time.Hour), l.Last.APIs, key)
	must(t, e)
	_, e = f.db.Exec(ctx, "UPDATE discovery_history SET raw=$1 WHERE revision=1", expiring)
	must(t, e)
	must(t, os.Chmod(file, 0644))
	expect(t, f.svc.RenewDiscovery(ctx) != nil, "insecure key")
	noticeCount(t, f, "SELECT count(*) FROM notification_events WHERE kind='discovery.alert'", 2)
	must(t, os.Chmod(file, 0600))
	must(t, f.svc.RenewDiscovery(ctx))
	must(t, f.svc.RenewDiscovery(ctx))
	must(t, f.svc.SyncDiscovery(ctx))
	must(t, l.Refresh(ctx, f.server.Client().Transport, time.Now()))
	expect(t, l.Last.Revision == 2 && len(l.Last.APIs) == 2, "renewed once")
	publish := func() {
		delete(input, "draftID")
		input["action"] = "save"
		must(t, f.admin.Do(ctx, "POST", path, input, nil))
		must(t, f.admin.Do(ctx, "GET", path, nil, &view))
		input["action"] = "publish"
		input["draftID"] = view.Pending.ID
		must(t, f.admin.Do(ctx, "POST", path, input, nil))
	}
	input["previous"] = 2
	input["apis"] = []string{f.server.URL}
	expect(t, f.admin.Do(ctx, "POST", path, input, nil) != nil, "missing action")
	publish()
	input["previous"] = 3
	input["apis"] = l.Last.APIs
	publish()
	must(t, l.Refresh(ctx, f.server.Client().Transport, time.Now()))
	expect(t, l.Last.Revision == 4 && len(l.Last.APIs) == 2, "rollback reissue")
}
