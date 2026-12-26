package control_test

import (
	"fastcat.local/platform/api"
	"testing"
)

func TestIndependentForward(t *testing.T) {
	f := machineLab(t)
	ctx := t.Context()
	host := machineHost(t, f, "edge-a")
	const path = "/v1/admin/forwards"
	rule := api.ForwardRule{Name: "test", Hosts: []string{"edge-a"}, Protocol: "udp", Port: 45321, Address: "test.example.invalid", Destination: 443, Enabled: true}
	var saved api.ForwardRule
	must(t, f.admin.Do(ctx, "POST", path, rule, &saved))
	expect(t, saved.Version == 1 && saved.ID != "", "missing rule")
	expect(t, f.admin.Do(ctx, "POST", path, rule, nil) != nil, "port conflict")
	must(t, host.Sync(ctx))
	var list []api.ForwardRule
	must(t, f.admin.Do(ctx, "GET", path, nil, &list))
	expect(t, len(list) == 1 && list[0].ID == saved.ID, "list")
	saved.Enabled = false
	var updated api.ForwardRule
	must(t, f.admin.Do(ctx, "POST", path, saved, &updated))
	must(t, host.Sync(ctx))
	expect(t, f.admin.Do(ctx, "POST", path+"/remove", saved, nil) != nil, "stale revision")
	must(t, f.admin.Do(ctx, "POST", path+"/remove", updated, nil))
}
