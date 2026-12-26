package control_test

import (
	"errors"
	"fastcat.local/platform/api"
	"testing"
	"time"
)

func TestCloudReferenceScope(t *testing.T) {
	f := newFixture(t, time.Minute)
	f.publish(t, "edge.example.test:2755")
	ctx := t.Context()
	const path = "/v1/admin/cloud-references"
	type M = map[string]any
	type result struct {
		Links []struct{ Kind, Name, Domain string }
	}
	var out result
	manager := f.admin
	query := M{"domains": []string{"EDGE.EXAMPLE.TEST."}}
	must(t, manager.Do(ctx, "POST", "/v1/admin/settings", M{"revision": 1, "urls": M{"website": "https://edge.example.test:8443", "admin": "https://other.example.test"}}, nil))
	must(t, manager.Do(ctx, "POST", path, query, &out))
	expect(t, len(out.Links) == 2 && out.Links[0].Kind == "node" && out.Links[1].Name == "官网", "exact refs %+v", out)
	ops, _ := f.staffAccount(t, "opsusage", "ops")
	must(t, ops.Do(ctx, "POST", path, query, &out))
	expect(t, len(out.Links) == 1 && out.Links[0].Kind == "node", "ops received platform settings")
	expect(t, manager.Do(ctx, "POST", path, M{"domains": []string{"https://edge.example.test"}}, nil) != nil, "URL accepted")
	employee, _ := f.staffAccount(t, "agent", "support")
	expect(t, errors.Is(employee.Do(ctx, "POST", path, query, nil), api.Error{Code: "forbidden"}), "employee read references")
	must(t, manager.Do(ctx, "POST", path, M{"domains": []string{"example.test"}}, &out))
	expect(t, len(out.Links) == 0, "suffix matched")
}
