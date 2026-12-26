package control_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/client"
	"fastcat.local/platform/sdk/remote"
)

func addAsset(t *testing.T, c client.Client, kind, name, value string) api.ResourceJob {
	t.Helper()
	in := api.ResourceRequest{Key: "inventory-" + kind, Spec: api.ResourceSpec{Provider: "manual", Account: "private", Kind: kind, Region: "test", Name: name, Value: value, External: "lab-" + kind, Monthly: 100}}
	var v api.ResourceJob
	must(t, c.Do(t.Context(), "POST", "/v1/admin/cloud/preview", in, &v))
	must(t, c.Do(t.Context(), "POST", "/v1/admin/cloud/confirm", api.Confirmation{ID: v.ID, Seal: v.Seal, Monthly: v.Spec.Monthly}, &v))
	return v
}
func TestCloudInventory(t *testing.T) {
	f := machineLab(t)
	ctx := t.Context()
	machineHost(t, f, "host-a")
	machineHost(t, f, "host-b")
	op, _ := f.staffAccount(t, "directory", "ops")
	cashier, _ := f.staffAccount(t, "cashier", "finance")
	const path = "/v1/admin/cloud/"
	var dir api.Inventory
	expect(t, cashier.Do(ctx, "GET", path+"inventory", nil, nil) != nil, "cashier saw machines")
	account := api.CloudAccount{Alias: "private", Vendor: "Test", Label: "主账号"}
	must(t, op.Do(ctx, "POST", path+"accounts", account, &account))
	expect(t, account.Version == 1, "credentials should not be required")
	bad := account
	bad.Version = 0
	expect(t, op.Do(ctx, "POST", path+"accounts", bad, nil) != nil, "duplicate alias")
	amount := int64(0)
	fee := api.HostExpense{Machine: "host-a", Currency: "USD", Monthly: &amount}
	must(t, op.Do(ctx, "POST", path+"expenses", fee, &fee))
	must(t, op.Do(ctx, "GET", path+"inventory", nil, &dir))
	expect(t, len(dir.Expenses) == 1 && len(dir.Accounts) == 1, "incomplete directory")
	report := func() []api.CostItem {
		var r api.CostPeriod
		must(t, op.Do(ctx, "GET", path+"costs/current", nil, &r))
		return r.Items
	}
	items := report()
	expect(t, len(items) == 2 && items[0].Amount != nil && *items[0].Amount == 0 && items[1].Amount == nil, "free confused with unknown %+v", items)
	// Freeze one snapshot before an existing machine is linked, then
	// verify historical accounting cannot change when the live view does.
	worker, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); f.svc.RunInventory(worker) }()
	defer func() { cancel(); <-done }()
	eventually(t, 4*time.Second, func() bool {
		var one int
		return f.db.QueryRow(ctx, "SELECT 1 FROM expense_periods LIMIT 1").Scan(&one) == nil
	})
	_, err := f.db.Exec(ctx, "UPDATE expense_periods SET period='2007-04'")
	must(t, err)
	h := addAsset(t, op, "host", "server-a", "192.0.2.1")
	link := api.ResourceLink{ID: h.ID, Agent: "host-a", Revision: h.Revision}
	must(t, op.Do(ctx, "POST", path+"link", link, &h))
	expect(t, op.Do(ctx, "POST", path+"expenses", fee, nil) != nil, "cloud machine overwritten")
	items = report()
	expect(t, len(items) == 2 && items[1].Machine == "host-a" && items[1].Currency == "CNY" && *items[1].Amount == 100, "double counted linked machine %+v", items)
	var old api.CostPeriod
	must(t, op.Do(ctx, "GET", path+"costs/2007-04", nil, &old))
	expect(t, len(old.Items) == 2 && old.Items[0].Currency == "USD" && old.Items[0].Amount != nil && *old.Items[0].Amount == 0 && old.Items[1].Amount == nil, "history rewritten %+v", old)
	expect(t, op.Do(ctx, "GET", path+"costs/2007-15", nil, nil) != nil, "invalid period")
	var machines []api.Machine
	must(t, op.Do(ctx, "GET", "/v1/admin/machines", nil, &machines))
	expect(t, machines[0].Resource == h.ID && machines[0].CloudAccount == "private" && machines[0].ResourceRevision == h.Revision && machines[1].ResourceRevision == 0, "no inbound link")
	link.Agent = ""
	expect(t, op.Do(ctx, "POST", path+"link", link, nil) != nil, "stale unlink succeeded")
	link.Revision = machines[0].ResourceRevision
	must(t, op.Do(ctx, "POST", path+"link", link, nil))
	expect(t, len(report()) == 3, "unlink destroyed cloud resource")
	machines = nil
	must(t, op.Do(ctx, "GET", "/v1/admin/machines", nil, &machines))
	expect(t, machines[0].Resource == "" && machines[0].ResourceRevision == 0 && machines[0].CloudAccount == "", "stale binding after unlink")
	j := addAsset(t, op, "dns", "edge.example.invalid", "192.0.2.2")
	edit := api.InventoryChange{ID: j.ID, Revision: j.Revision, Value: "192.0.2.3"}
	var result api.InventoryPreview
	must(t, op.Do(ctx, "POST", path+"change/preview", edit, &result))
	expect(t, result.Current.Value != result.Proposed.Value, "missing diff")
	edit.Token = result.Token
	edit.Value = "192.0.2.4"
	expect(t, op.Do(ctx, "POST", path+"change/apply", edit, nil) != nil, "modified DNS after review")
	edit.Value = result.Proposed.Value
	must(t, op.Do(ctx, "POST", path+"change/apply", edit, nil))
	expect(t, op.Do(ctx, "POST", path+"change/apply", edit, nil) != nil, "stale configuration")
}
func TestVerifiedMirror(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t, time.Minute)
	op, _ := f.staffAccount(t, "storage", "ops")
	publisher, _ := f.staffAccount(t, "ship", "publisher")
	j := addAsset(t, op, "bucket", "distribution", "releases")
	dir := t.TempDir()
	paths, _ := json.Marshal(map[string]string{j.ID: dir})
	must(t, f.svc.ConfigureMirrors(string(paths)))
	pub, key, e := ed25519.GenerateKey(rand.Reader)
	must(t, e)
	bootstrap := remote.Bootstrap{URLs: []string{f.server.URL + "/oss/fastcat.json"}, Deployment: "mirror-lab", PublicKey: pub, Minimum: 1}
	must(t, f.svc.ConfigurePublic(bootstrap))
	now := time.Now()
	d := remote.Document{Releases: []remote.Release{}, Format: remote.Format, Revision: 1, Deployment: bootstrap.Deployment, Issued: now.Unix(), Expires: now.Add(time.Hour).Unix(), Sites: []string{f.server.URL}, API: f.server.URL, Terms: f.server.URL + "/terms", Privacy: f.server.URL + "/privacy", Features: remote.Features{Latency: "icon"}}
	data, e := remote.Sign(d, key)
	must(t, e)
	must(t, publisher.Do(ctx, "POST", "/v1/admin/releases", api.PublishConfig{Digest: d.Digest(), Document: string(data)}, nil))
	path := "/v1/admin/cloud/" + j.ID + "/mirror"
	act := func(action string) string {
		var m api.MirrorReceipt
		must(t, op.Do(ctx, "POST", path, map[string]string{"action": action}, &m))
		return m.State
	}
	expect(t, publisher.Do(ctx, "POST", path, map[string]string{"action": "retry"}, nil) != nil, "wrong job could manage mirrors")
	expect(t, act("check") == "mismatch" && act("retry") == "synced", "missing object not recovered")
	var v api.Inventory
	must(t, op.Do(ctx, "GET", "/v1/admin/cloud/inventory", nil, &v))
	expect(t, len(v.Mirrors) == 1 && v.Mirrors[0].State == "synced", "sync state lost")
	file := filepath.Join(dir, "fastcat.json")
	must(t, os.WriteFile(file, []byte("{}"), 0644))
	expect(t, act("check") == "mismatch" && act("retry") == "synced", "stale object not detected")
	_, e = f.db.Exec(ctx, "UPDATE release_history SET raw='{}'::bytea")
	must(t, e)
	expect(t, act("retry") == "invalid", "tampered release copied")
	disk, e := os.ReadFile(file)
	must(t, e)
	expect(t, string(disk) == string(data), "last verified object lost")
}
