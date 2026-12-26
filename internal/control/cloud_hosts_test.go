package control_test

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"fastcat.local/platform/api"
	"testing"
	"time"
)

func TestCloudMachineAssociation(t *testing.T) {
	mockCloud(t)
	f, hosts := routeFixture(t, "exit-1", "front-a")
	in := api.RouteInput{Key: "impact-preview-0001", Mode: "forward", Name: "节点影响测试", Exit: "exit-1", Front: "front-a", Rate: 10000, Plans: []string{"test"}}
	p := previewRoute(t, f, in)
	stage(t, f, p)
	activation(t, f, hosts, p)
	ctx := t.Context()
	type obj = map[string]any
	call := func(a string, d obj, out any) error { return f.admin.Do(ctx, "POST", cloudDesk+a, d, out) }
	must(t, call("account-save", obj{"name": "模拟", "provider": "aliyun", "key": "mock-id", "secret": "mock-secret"}, nil))
	key := obj{"account_id": "1", "region": "cn-hangzhou", "page": 1}
	var list struct {
		Items []struct {
			Association struct {
				ID, Name, Machine string
				Impact            string `json:"impact_version"`
				Revision          int
				Nodes             []string
			}
		}
	}
	must(t, call("instances", key, &list))
	expect(t, len(list.Items) == 1, "no instances")
	row := list.Items[0].Association
	path := "/v1/admin/cloud-hosts/" + row.ID
	op := func(id string, rev int) error {
		return f.admin.Do(ctx, "POST", path, obj{"machine": id, "revision": rev, "unlink": id == ""}, nil)
	}
	must(t, op("front-a", 1))
	expect(t, op("", 1) != nil, "stale unlink")
	expect(t, call("account-delete", obj{"id": 1, "confirmed": true}, nil) != nil, "linked account deleted")
	must(t, call("instances", key, &list))
	v := list.Items[0].Association
	expect(t, v.ID == row.ID && v.Machine == "front-a" && len(v.Nodes) == 1, "impact %+v", v)
	args := obj{"account_id": 1, "region": "cn-hangzhou", "instance": "i-test", "operation": "reboot", "confirmed": true}
	expect(t, call("instance-action", args, nil) != nil, "stale approval")
	expect(t, v.Impact != "", "missing impact version")
	args["impact_version"] = v.Impact
	_, err := f.db.Exec(ctx, "UPDATE lines SET name='已调整的节点' WHERE name='节点影响测试'")
	must(t, err)
	expect(t, call("instance-action", args, nil) != nil, "accepted stale impact")
	must(t, call("instances", key, &list))
	args["impact_version"] = list.Items[0].Association.Impact
	must(t, call("instance-action", args, nil))
	var page struct {
		Total int
		Items []struct{ ID, Page, Reference, Target, Result string }
	}
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/tasks/search", obj{"conditions": []obj{{"field": "object", "op": "=", "value": "i-test"}}}, &page))
	expect(t, page.Total == 3 && page.Items[0].Page == "cloudHosts" && page.Items[0].Result == "submitted", "wrong task summary %+v", page)
	var d struct {
		Task  struct{ Region string }
		Items []struct{ State string }
	}
	must(t, f.admin.Do(ctx, "GET", "/v1/admin/tasks/"+page.Items[0].ID, nil, &d))
	expect(t, d.Task.Region == "cn-hangzhou", "missing resource")
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/tasks/search", obj{"conditions": []obj{{"field": "object", "op": "=", "value": in.Key}}}, &page))
	expect(t, page.Total == 1, "route tasks %+v", page)
	must(t, f.admin.Do(ctx, "GET", "/v1/admin/tasks/"+page.Items[0].ID, nil, &d))
	expect(t, len(d.Items) == 1 && d.Items[0].State == "active", "missing live deployment %+v", d)
	emp, _ := f.staffAccount(t, "support", "support")
	expect(t, emp.Do(ctx, "GET", "/v1/admin/tasks/"+page.Items[0].ID, nil, nil) != nil, "exposed deployment")
	expect(t, emp.Do(ctx, "GET", "/v1/admin/cloud-hosts", nil, nil) != nil, "staff read cloud")
	must(t, op("", 2))
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/machines/prepare", obj{"name": "new", "address": "unit.example.invalid", "cloud": v.ID, "cloud_revision": 3}, nil))
	var out []struct{ Machine string }
	must(t, f.admin.Do(ctx, "GET", "/v1/admin/cloud-hosts", nil, &out))
	expect(t, len(out) == 1 && out[0].Machine != "", "missing reservation")
}
func TestCloudCreationReplay(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	path := cloudDesk + "instance-create"
	payload := map[string]any{"account_id": "1", "region": "test", "token": "same-operation"}
	key := api.Hash([]byte("1|test|same-operation"))
	raw, _ := json.Marshal(payload)
	mac := hmac.New(sha256.New, f.svc.Key.Seed())
	mac.Write([]byte("cloud-create-v1\x00"))
	mac.Write(raw)
	_, err := f.db.Exec(ctx, `INSERT INTO cloud_create_receipts VALUES($1,'request-1',1,'test','confirmed','{"instances":["existing"]}',0,$2)`, key, mac.Sum(nil))
	must(t, err)
	var out json.RawMessage
	must(t, f.admin.Do(ctx, "POST", path, payload, &out))
	var v struct{ Instances []string }
	must(t, json.Unmarshal(out, &v))
	expect(t, len(v.Instances) == 1 && v.Instances[0] == "existing", "receipt lost")
	payload["region_hint"] = "changed"
	expect(t, f.admin.Do(ctx, "POST", path, payload, &out) != nil, "mismatched replay returned a successful receipt")
	delete(payload, "region_hint")
	_, err = f.db.Exec(ctx, "UPDATE cloud_create_receipts SET status='verify'")
	must(t, err)
	expect(t, f.admin.Do(ctx, "POST", path, payload, nil) != nil, "unconfirmed creation repeated")
}
