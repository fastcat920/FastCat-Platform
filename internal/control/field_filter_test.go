package control_test

import (
	"fastcat.local/platform/api"
	"testing"
	"time"
)

func TestFieldFilter(t *testing.T) {
	f := newFixture(t, time.Minute)
	type row = map[string]string
	var result api.MemberPage
	query := func(rows ...row) error {
		return f.admin.Do(t.Context(), "POST", "/v1/admin/members/search", map[string]any{"conditions": rows}, &result)
	}
	must(t, query(row{"field": "email", "op": "contains", "value": "DEVICE-TEST"}, row{"field": "id", "op": ">=", "value": "1"}, row{"field": "id", "op": "<", "value": "100"}, row{"field": "devices", "op": ">=", "value": "0"}))
	expect(t, len(result.Members) == 1 && result.Members[0].Email == mail, "combined fields")
	must(t, query(row{"field": "email", "op": "contains", "value": "%"}))
	expect(t, len(result.Members) == 0, "wildcard matched")
	for _, r := range []row{{"field": "unknown", "op": "=", "value": "1"}, {"field": "id", "op": "contains", "value": "1"}, {"field": "email", "op": "OR", "value": "1"}, {"field": "limit", "op": "=", "value": "invalid"}} {
		expect(t, query(r) != nil, "accepted invalid condition")
	}
}
