package control_test

import (
	"fastcat.local/platform/api"
	"fastcat.local/platform/network/service"
	"testing"
)

func TestDirectNodeDraft(t *testing.T) {
	f, _ := routeFixture(t)
	ctx := t.Context()
	_, err := f.db.Exec(ctx, "INSERT INTO access_groups(id,name) VALUES('test-group','demo')")
	must(t, err)
	var d struct{ Host, Line string }
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/node-drafts", map[string]any{"name": "demo", "address": "demo.example.invalid", "port": 30501, "groups": []string{"test-group"}, "plans": []string{}, "rate_bp": 10000}, &d))
	expect(t, d.Host != "" && d.Line != "", "missing identifiers")
	must(t, f.svc.ReconcileRoutes(ctx))
	var count int
	must(t, f.db.QueryRow(ctx, "SELECT count(*) FROM lines WHERE id=$1", d.Line).Scan(&count))
	expect(t, count == 0, "premature publication")
	m := machineHost(t, f, d.Host)
	_, err = f.db.Exec(ctx, "UPDATE machines SET address='127.0.0.1' WHERE id=$1", d.Host)
	must(t, err)
	_, err = f.db.Exec(ctx, `UPDATE node_drafts SET config=jsonb_set(config,'{address}','"127.0.0.1"') WHERE host=$1`, d.Host)
	must(t, err)
	must(t, f.svc.ReconcileRoutes(ctx))
	var p api.RoutePlan
	must(t, f.db.QueryRow(ctx, "SELECT plan FROM route_jobs WHERE line_id=$1", d.Line).Scan(&p))
	activation(t, f, []*service.Machine{m}, p)
	must(t, f.db.QueryRow(ctx, "SELECT count(*) FROM access_lines WHERE line_id=$1 AND group_id='test-group'", d.Line).Scan(&count))
	expect(t, count == 1, "group not linked")
}
