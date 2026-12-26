package control_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"testing"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/remote"
)

func TestExtendedHistorySearch(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	c := f.device(t)
	_, err := c.Login(ctx, mail, pass, "history")
	must(t, err)
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	must(t, err)
	must(t, f.svc.ConfigurePublic(remote.Bootstrap{URLs: []string{f.server.URL + "/oss/fastcat.json"}, Deployment: "history-lab", PublicKey: pub, Minimum: 3}))
	noticeExec(t, f, `INSERT INTO release_history(deployment,revision,digest,raw,actor,summary) SELECT d,n,'digest'||n,'raw-secret','manager',jsonb_build_object('revision',n,'published',n) FROM generate_series(1,209) n CROSS JOIN unnest(ARRAY['history-lab','other-lab']) d`)
	noticeExec(t, f, `INSERT INTO client_release_history(revision,catalog,platform,action,actor,published,build,version,stamp) SELECT n,'{}','linux','publish','manager',n,n,'2.0.'||n,'stamp' FROM generate_series(1,209) n`)
	noticeExec(t, f, `INSERT INTO coupon_batches(id,author,title,created,approved_digest,request_hash,recipients,scope) SELECT 'c-'||n,'manager','batch-'||n,n,'digest','hash',n,'segment' FROM generate_series(1,209) n`)
	noticeExec(t, f, `WITH added AS (
 INSERT INTO release_funnel(deployment,platform,version,build,device) SELECT d,'linux','2.0.'||n,n,(SELECT id FROM devices LIMIT 1) FROM generate_series(1,209) n CROSS JOIN unnest(ARRAY[$1::text,'other-lab']) d RETURNING *)
 INSERT INTO desktop_update_events SELECT deployment,platform,build,device,'install_failed',build FROM added`, remote.PanelDeployment)
	support, _ := f.staffAccount(t, "support-history", "support")
	type M = map[string]any
	type page struct {
		Total int
		Items []M
	}
	for _, tt := range []struct{ path, field, want string }{{"campaigns/search", "count", "title"}, {"releases/history", "build", "version"}, {"releases/exceptions", "build", "devices"}, {"releases/config-history", "revision", "digest"}} {
		path := "/v1/admin/" + tt.path
		var results page
		must(t, f.admin.Do(ctx, "POST", path, M{"offset": 200}, &results))
		expect(t, results.Total == 209 && len(results.Items) == 9, "%s failed page 5 total=%d returned=%d", path, results.Total, len(results.Items))
		must(t, f.admin.Do(ctx, "POST", path, M{"conditions": []M{{"field": tt.field, "op": "=", "value": "2"}}}, &results))
		expect(t, results.Total == 1 && len(results.Items) == 1 && results.Items[0][tt.want] != nil, "%s missed early record", path)
		for _, field := range []string{"raw", "actor", "catalog", "stamp", "device", "request_hash", "approved_digest"} {
			expect(t, results.Items[0][field] == nil, "sensitive history field %s", field)
		}
		expect(t, errors.Is(support.Do(ctx, "POST", path, M{}, nil), api.Error{Code: "forbidden"}), "employee saw %s", path)
		expect(t, f.admin.Do(ctx, "POST", path, M{"conditions": []M{{"field": "raw", "op": "contains", "value": "secret"}}}, nil) != nil, "unknown field %s", path)
	}
}
