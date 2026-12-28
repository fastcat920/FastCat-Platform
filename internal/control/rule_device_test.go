package control_test

import (
	"fastcat.local/platform/api"
	"fastcat.local/platform/network/split"
	"fastcat.local/platform/sdk/client"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRuleDevice(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	f.publish(t, "localhost:12346")
	c := f.device(t)
	c.Platform = "android"
	_, e := c.Login(ctx, mail, pass, "test")
	must(t, e)
	before, e := c.Network(ctx)
	must(t, e)
	var files api.RuleSet
	put := func(i int, row string) {
		raw, err := split.Pack([]string{row})
		must(t, err)
		files[i] = api.RuleFile{Digest: api.Hash(raw), Count: 1, Size: len(raw)}
		_, err = f.db.Exec(ctx, "INSERT INTO rule_objects VALUES($1,$2)", files[i].Digest, raw)
		must(t, err)
	}
	publish := func(rev int) {
		_, e = f.db.Exec(ctx, "UPDATE rule_catalog SET checked=1,candidate=$1", files)
		must(t, e)
		must(t, f.admin.Do(ctx, "POST", "/v1/admin/client-routing/library", map[string]any{"action": "publish", "checked": 1, "platform": "android", "percent": 100, "revision": rev}, nil))
	}
	put(0, "z.test")
	put(1, "2.2.2.0/24")
	put(2, "2001:db8::/32")
	publish(0)
	old, e := c.Network(ctx)
	must(t, e)
	expect(t, old.Library == nil && old.Version == before.Version, "legacy")
	dir := t.TempDir()
	r := client.NewRuleCache(dir, "site")
	defer r.Close()
	c.Rules = r
	n, changed, e := c.NetworkIfChanged(ctx, old.Version)
	must(t, e)
	expect(t, changed && n.Library != nil && n.Library.Valid(), "manifest")
	wait := func(rev int64) {
		end := time.Now().Add(6 * time.Second)
		for time.Now().Before(end) && r.Status().Revision != rev {
			time.Sleep(10 * time.Millisecond)
		}
		if r.Status().Revision != rev {
			t.Fatal(r.Status())
		}
	}
	wait(1)
	var overview struct{ Network api.Network }
	must(t, c.Do(ctx, "GET", "/v1/client/overview", nil, &overview))
	expect(t, overview.Network.Library != nil && overview.Network.Library.Valid() && len(overview.Network.Trust) == 0, "overview rules")
	oldLib := r.Library()
	expect(t, split.NewWithLibrary(split.Config{}, oldLib).Direct("a.z.test"), "new domain")
	_, changed, e = c.NetworkIfChanged(ctx, n.Version)
	must(t, e)
	expect(t, !changed, "304")
	const path = "/v1/admin/client-routing/library"
	var summary struct {
		Stats []struct{ Revision, Total, Ready, Failed int }
		State struct{ Settings struct{ Weekly bool } }
	}
	must(t, f.admin.Do(ctx, "GET", path, nil, &summary))
	expect(t, len(summary.Stats) == 1 && summary.Stats[0].Total == 1 && summary.Stats[0].Ready == 1 && summary.Stats[0].Revision == 1 && !summary.State.Settings.Weekly, "report %#v", summary)
	put(0, "new.test")
	publish(1)
	n, e = c.Network(ctx)
	must(t, e)
	r.Poll(c, n.Library, true)
	wait(2)
	expect(t, r.Library() != oldLib, "hot reload")
	must(t, os.WriteFile(filepath.Join(dir, api.Hash([]byte("site")), files[0].Digest), []byte("bad"), 0600))
	cached := client.NewRuleCache(dir, "site")
	defer cached.Close()
	expect(t, cached.Status().Revision == 1, "fallback")
	n.Library.Signature[0] ^= 1
	cached.Poll(c, n.Library, true)
	expect(t, cached.Status().State == "retry" && cached.Status().Revision == 1, "bad signature")
	c.Platform = "ios"
	n, e = c.Network(ctx)
	must(t, e)
	expect(t, n.Library == nil, "scope")
	undo := map[string]any{"action": "restore", "revision": 2, "restore": 1, "platform": "android", "percent": 100}
	must(t, f.admin.Do(ctx, "POST", path, undo, nil))
	expect(t, f.admin.Do(ctx, "POST", path, undo, nil) != nil, "reject stale admin")
	c.Platform = "android"
	n, e = c.Network(ctx)
	must(t, e)
	wait(3)
	expect(t, n.Library.Revision == 3 && split.NewWithLibrary(split.Config{}, r.Library()).Direct("a.z.test"), "rollback content")

}
