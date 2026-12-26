package control_test

import (
	"bytes"
	"encoding/json"
	"fastcat.local/platform/api"
	"testing"
	"time"
)

func TestDeliveryPreview(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	f.publish(t, "localhost:12346")
	c := f.device(t)
	_, err := c.Login(ctx, mail, pass, "handset")
	must(t, err)
	actual, err := c.Network(ctx)
	must(t, err)
	var member int64
	var dev string
	must(t, f.db.QueryRow(ctx, `SELECT a.member_no,d.id FROM accounts a JOIN devices d ON d.account_id=a.id WHERE a.email=$1`, mail).Scan(&member, &dev))
	_, err = f.db.Exec(ctx, "UPDATE devices SET last_seen=1")
	must(t, err)
	var result struct {
		Nodes                []struct{ ID string }
		Groups               []api.Group
		Version, Unavailable string
		Skipped              []any
	}
	path := "/v1/admin/network/preview"
	preview := func(v any) {
		t.Helper()
		var raw json.RawMessage
		must(t, f.admin.Do(ctx, "POST", path, v, &raw))
		must(t, json.Unmarshal(raw, &result))
		for _, x := range []string{"trust", "grant", "address", "server_name", "localhost:12346", "token", "private_key"} {
			expect(t, !bytes.Contains(raw, []byte(x)), "leaked field %s", x)
		}
	}
	preview(map[string]any{"member": member, "device": dev})
	expect(t, len(result.Nodes) == 1 && result.Nodes[0].ID == actual.Lines[0].ID && result.Version == actual.Version, "preview mismatch %+v", result)
	expect(t, f.admin.Do(ctx, "POST", path, map[string]any{"email": mail, "device": "unknown"}, nil) != nil, "foreign device")
	employee, _ := f.staffAccount(t, "support", "support")
	expect(t, employee.Do(ctx, "POST", path, map[string]string{"email": mail}, nil) != nil, "employee preview")
	var unchanged bool
	must(t, f.db.QueryRow(ctx, "SELECT (SELECT max(last_seen) FROM devices)=1 AND NOT EXISTS(SELECT FROM grants)").Scan(&unchanged))
	expect(t, unchanged, "preview mutated client access")
	_, err = f.db.Exec(ctx, "UPDATE lines SET enabled=false WHERE id='direct'")
	must(t, err)
	preview(map[string]string{"email": mail})
	expect(t, len(result.Nodes) == 0 && len(result.Skipped) == 1 && result.Unavailable == "no_authorized_line", "offline mismatch %+v", result)
	_, err = f.db.Exec(ctx, "UPDATE accounts SET suspended=true WHERE email=$1", mail)
	must(t, err)
	preview(map[string]string{"email": mail})
	expect(t, result.Unavailable == "suspended", "suspended preview")
}
