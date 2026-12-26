package control_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"fastcat.local/platform/internal/clouddesk"
)

const cloudDesk = "/v1/admin/cloud-desk/"

func requireCloudRuntime(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("php"); err != nil && os.Getenv("FCP_CLOUD_PHP") == "" {
		t.Skip("requires php-cli")
	}
}

func TestCloudDeskResources(t *testing.T) {
	requireCloudRuntime(t)
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	staff, _ := f.staffAccount(t, "desk-staff", "support")
	type data = map[string]any
	post := func(action string, in, out any) error { return f.admin.Do(ctx, "POST", cloudDesk+action, in, out) }
	var result json.RawMessage
	call := func(action string, in data) {
		t.Helper()
		must(t, post(action, in, &result))
	}
	expect(t, staff.Do(ctx, "POST", cloudDesk+"overview", data{}, nil) != nil, "staff accessed resource accounts")
	for _, a := range []string{"backup", "restore", "login", "ssl.tick", "account.export", "import.v1"} {
		expect(t, post(a, data{}, nil) != nil, "exposed legacy endpoint %s", a)
	}
	call("overview", data{})
	expect(t, bytes.Contains(result, []byte("fastcat-oss-v1")), "missing default OSS template")
	const hidden = "test-only-disposable-cloud-value"
	const key = "test-only-disposable-cloud-id"
	call("account.save", data{"name": "资源 A", "provider": "aliyun", "key": key, "secret": hidden, "note": "备注 A"})
	expect(t, string(result) == "1", "unexpected account ID")
	call("account.save", data{"id": 1, "name": "已修改", "provider": "aliyun"})
	call("account.save", data{"name": "CF", "provider": "cloudflare", "token": hidden})
	call("gtm.catalog", data{"account_id": 1})
	expect(t, bytes.Contains(result, []byte("AddressPool")), "no GTM commands")
	call("target.save", data{"account_id": 1, "name": "OSS 备份", "region": "cn-hangzhou", "key": "config.json", "bucket": "example-bucket"})
	expect(t, post("account.delete", data{"id": 1, "confirmed": true}, nil) != nil, "deleted referenced account")
	expect(t, post("account.delete", data{"id": 2}, nil) != nil, "deleted account without confirmation")
	expect(t, post("ssl.add", data{"domain": "127.0.0.1"}, nil) != nil, "accepted private certificate target")
	call("ssl.list", data{})
	call("notify.list", data{})
	call("config.settings", data{"xor_key": hidden, "generate_signing": true})
	var defaults json.RawMessage
	var err error
	defaults, err = os.ReadFile("../clouddesk/runtime/client-defaults.json")
	must(t, err)
	draft := data{"plan_id": 1, "mode": "signed_xor_v2", "content": defaults, "summary": "草稿检查"}
	call("config.save", draft)
	draft["id"] = 1
	expect(t, post("config.save", draft, nil) != nil, "stale edit was accepted")
	call("config.preview", data{"id": 1})
	expect(t, bytes.Contains(result, []byte("fastcat-config-v2")), "no signed preview")
	call("config.clone", data{"id": 1})
	call("overview", data{})
	for _, field := range []string{key, hidden, "signing_secret", "\"credentials\":", "\"xor_key\":"} {
		expect(t, !bytes.Contains(result, []byte(field)), "secret exposed")
	}
	for _, field := range []string{"已修改", "备注 A", "OSS 备份", "草稿检查", "复制版本", "signing_public"} {
		expect(t, bytes.Contains(result, []byte(field)), "missing %s", field)
	}
	var state []byte
	must(t, f.db.QueryRow(ctx, "SELECT state FROM cloud_desk").Scan(&state))
	expect(t, len(state) > 4096 && !bytes.Contains(state, []byte(hidden)) && !bytes.Contains(state, []byte("草稿检查")), "state was not encrypted")
	call("account.delete", data{"id": 2, "confirmed": true})
	var audit int
	must(t, f.db.QueryRow(ctx, "SELECT count(*) FROM audit_events WHERE target='account-save' AND outcome='ok'").Scan(&audit))
	expect(t, audit == 3, "missing account audit")
}

func TestCloudDeskIsolation(t *testing.T) {
	requireCloudRuntime(t)
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	key := f.svc.Key.Seed()
	var group sync.WaitGroup
	const jobs = 7
	for i := 0; i < jobs; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			_, err := clouddesk.Execute(ctx, f.db, key, "operator", "account.save", json.RawMessage(`{"name":"sample","provider":"cloudflare","token":"fixture"}`))
			if err != nil {
				t.Error(err)
			}
		}()
	}
	group.Wait()
	state, err := clouddesk.Execute(ctx, f.db, key, "operator", "overview", json.RawMessage("{}"))
	must(t, err)
	expect(t, strings.Count(string(state), "has_credentials") == jobs, "concurrent update lost")
	_, err = clouddesk.Execute(ctx, f.db, bytes.Repeat([]byte{9}, 32), "operator", "overview", json.RawMessage("{}"))
	expect(t, err != nil, "accepted different encryption key")
	const id = "00000000aaaabbbbccccdddd00000000"
	part := clouddesk.Part{ID: id, Index: 0, Content: bytes.Repeat([]byte("Z"), clouddesk.ChunkSize)}
	must(t, clouddesk.Stage(ctx, f.db, key, "session-a", part))
	input := json.RawMessage(`{"upload_id":"` + id + `","size":524289,"confirmed":true}`)
	_, err = clouddesk.Assemble(ctx, f.db, key, "session-a", input)
	expect(t, err != nil, "accepted incomplete upload")
	part.Index = 1
	part.Content = []byte("Y")
	must(t, clouddesk.Stage(ctx, f.db, key, "session-a", part))
	_, err = clouddesk.Assemble(ctx, f.db, key, "session-b", input)
	expect(t, err != nil, "accepted another session's upload")
	complete, err := clouddesk.Assemble(ctx, f.db, key, "session-a", input)
	must(t, err)
	var decoded struct {
		Content []byte `json:"content_base64"`
	}
	must(t, json.Unmarshal(complete, &decoded))
	expect(t, len(decoded.Content) == clouddesk.ChunkSize+1 && decoded.Content[clouddesk.ChunkSize] == 'Y', "upload mismatch")
	_, err = clouddesk.Assemble(ctx, f.db, key, "session-a", input)
	expect(t, err != nil, "replayed an upload")
}

func TestCloudDeskPublication(t *testing.T) {
	flag := mockCloud(t)
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	type obj = map[string]any
	var result json.RawMessage
	post := func(name string, value obj) error { return f.admin.Do(ctx, "POST", cloudDesk+name, value, &result) }
	call := func(name string, value obj) {
		t.Helper()
		if err := post(name, value); err != nil {
			t.Fatalf("%s failed %v", name, err)
		}
		expect(t, !bytes.Contains(result, []byte("frozen")) && !bytes.Contains(result, []byte("mock-secret")), "publication leaked protected snapshot")
	}
	call("overview", obj{})
	call("account-save", obj{"provider": "aliyun", "name": "云账号", "key": "mock-id", "secret": "mock-secret"})
	for _, path := range []string{"config.json", "fail-once.json"} {
		call("target-save", obj{"name": path, "account_id": 1, "region": "cn-hangzhou", "bucket": "bucket-one", "key": path})
	}
	call("plan-save", obj{"id": 1, "name": "发布测试", "template_id": 1, "targets": []int{1, 2}})
	call("config-settings", obj{"xor_key": "test-key-for-desk", "generate_signing": true})
	defaults, err := os.ReadFile("../clouddesk/runtime/client-defaults.json")
	must(t, err)
	defaults = bytes.ReplaceAll(defaults, []byte("example.com"), []byte("example.invalid"))
	defaults = bytes.ReplaceAll(defaults, []byte("\"enabled\": true"), []byte("\"enabled\": false"))
	call("config-save", obj{"plan_id": 1, "content": json.RawMessage(defaults), "mode": "signed_xor_v2", "summary": "发布验证"})
	expect(t, post("config-publish", obj{"id": 1, "targets": []int{1, 3}}) != nil, "allowed unbound target")
	must(t, os.WriteFile(flag, []byte("fixture"), 0600))
	object := obj{"account_id": 1, "key": "config.json", "bucket": "bucket-one", "region": "cn-hangzhou", "confirmed": true}
	call("object-impact", object)
	var check struct {
		Review     string
		References []struct {
			Name  string
			Plans []string
		}
		Published *struct{ Checksum string }
	}
	must(t, json.Unmarshal(result, &check))
	expect(t, check.Review != "" && len(check.References) == 1 && len(check.References[0].Plans) == 1 && check.Published == nil, "lost references %s", result)
	expect(t, post("object-delete", object) != nil, "unreviewed referenced delete")
	object["review"] = check.Review
	call("config-publish", obj{"id": 1, "targets": []int{1, 2}})
	type job struct {
		ID               int
		Status, Checksum string
	}
	var batch []job
	must(t, json.Unmarshal(result, &batch))
	expect(t, len(batch) == 2 && batch[0].Status == "success" && batch[1].Status == "failed" && len(batch[0].Checksum) == 64, "wrong publish result %+v", batch)
	call("overview", obj{})
	expect(t, bytes.Contains(result, []byte("partial")), "no partial version")
	expect(t, post("object-delete", object) != nil, "outdated object review")
	call("object-impact", object)
	must(t, json.Unmarshal(result, &check))
	expect(t, check.Published != nil && len(check.Published.Checksum) == 64 && check.Review != object["review"], "publication summary lost %s", result)
	must(t, os.Remove(flag))
	call("config-retry", obj{"id": batch[1].ID})
	var retry []job
	must(t, json.Unmarshal(result, &retry))
	expect(t, len(retry) == 1 && retry[0].Status == "success" && retry[0].Checksum == batch[1].Checksum, "failed retry %+v", retry)
	call("overview", obj{})
	expect(t, bytes.Contains(result, []byte("published")), "missing published version")
	call("config-publish", obj{"id": 1, "targets": []int{2}})
	expect(t, post("config-retry", obj{"id": batch[1].ID}) != nil, "retry after newer success")
}

func TestGtmUnknownResultNotReplayed(t *testing.T) {
	flag := mockCloud(t)
	f := newFixture(t, time.Minute)
	call := func(a, p string) (json.RawMessage, error) {
		t.Helper()
		return clouddesk.Execute(t.Context(), f.db, f.svc.Key.Seed(), "tester", a, json.RawMessage(p))
	}
	_, err := call("account.save", `{"provider":"aliyun","name":"测试","key":"mock-id","secret":"mock-secret"}`)
	must(t, err)
	prepare := func() string {
		t.Helper()
		result, err := call("gtm.preview", `{"account_id":1,"operation":"CreateCloudGtmAddressPool","parameters":{"AddressPoolName":"杭州地址池","AddressPoolType":"IPv4"}}`)
		must(t, err)
		var preview struct{ Ticket string }
		must(t, json.Unmarshal(result, &preview))
		if preview.Ticket == "" {
			t.Fatal("missing preview")
		}
		in, _ := json.Marshal(map[string]any{"account_id": 1, "ticket": preview.Ticket})
		return string(in)
	}
	old := prepare()
	must(t, os.WriteFile(flag, []byte("offline"), 0600))
	_, err = call("gtm.action", old)
	expect(t, err != nil, "wanted interrupted GTM write")
	must(t, os.Remove(flag))
	_, err = call("gtm.action", old)
	var fault *clouddesk.Fault
	expect(t, errors.As(err, &fault) && fault.Status == 409 && strings.Contains(fault.Message, "先回读"), "missing replay guard: %+v", fault)
	fresh := prepare()
	result, err := call("gtm.action", fresh)
	must(t, err)
	second, err := call("gtm.action", fresh)
	must(t, err)
	expect(t, bytes.Equal(result, second) && strings.Contains(string(result), "gtm-fixture"), "missing cached receipt")
	doc, err := call("gtm.history", `{"account_id":1}`)
	must(t, err)
	var events []struct{ Status string }
	must(t, json.Unmarshal(doc, &events))
	expect(t, len(events) == 2 && events[0].Status == "success" && events[1].Status == "failed", "unexpected GTM actions %+v", events)
}

func TestCloudDeskProviderActions(t *testing.T) {
	mockCloud(t)
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	call := func(a, p string) (string, error) {
		t.Helper()
		res, err := clouddesk.Execute(ctx, f.db, f.svc.Key.Seed(), "tester", a, json.RawMessage(p))
		return string(res), err
	}
	check := func(a, p string) string {
		t.Helper()
		res, err := call(a, p)
		must(t, err)
		return res
	}
	check("overview", `{}`)
	check("account.save", `{"provider":"aliyun","name":"模拟","key":"mock-id","secret":"mock-secret"}`)
	check("account.save", `{"provider":"cloudflare","name":"CF","token":"mock-cf"}`)
	for _, probe := range []string{"regions", "storage", "dns"} {
		status := check("account.verify", `{"account_id":1,"region":"cn-hangzhou","check":"`+probe+`"}`)
		expect(t, strings.Contains(status, `"ok":true`), "probe %s failed %s", probe, status)
	}
	_, replaceErr := call("account.save", `{"id":2,"provider":"cloudflare","name":"new","token":"bad-credential"}`)
	expect(t, replaceErr != nil && !strings.Contains(replaceErr.Error(), "bad-credential"), "failed check changed account or leaked credential")
	status := check("account.verify", `{"account_id":2,"check":"zones"}`)
	expect(t, strings.Contains(status, `"ok":true`), "failed check did not preserve credentials")
	check("account.save", `{"id":2,"revision":1,"provider":"cloudflare","name":"CF","token":"mock-cf","check":"zones"}`)
	_, staleErr := call("account.save", `{"id":2,"revision":1,"provider":"cloudflare","name":"old"}`)
	expect(t, staleErr != nil, "stale edit accepted")
	_, err := call("cf.test", `{"account_id":2}`)
	var fault *clouddesk.Fault
	expect(t, errors.As(err, &fault) && strings.Contains(fault.Message, "[已隐藏]") && !strings.Contains(fault.Message, "mock-cf"), "credential echoed on provider failure")
	_, err = call("account.save", `{"provider":"cloudflare","name":"CF2","token":"A\nB"}`)
	expect(t, err != nil, "embedded newline accepted")
	_, err = call("instance.action", `{"account_id":1,"region":"cn-hangzhou","instance":"i-test","operation":"reboot"}`)
	expect(t, err != nil, "confirmation bypassed")
	res := check("instance.action", `{"account_id":1,"region":"cn-hangzhou","instance":"i-test","operation":"reboot","confirmed":true}`)
	expect(t, strings.Contains(res, "req-reboot"), "instance action not dispatched")
	for _, item := range []struct{ action, in, want string }{
		{"dns.save", `{"account_id":1,"domain":"example.net","record":"test-record","payload":{"RR":"edge","Type":"A","Value":"192.0.2.13","TTL":600}}`, "confirmed"},
		{"dns.save", `{"account_id":1,"domain":"example.net","record":"test-record","payload":{"RR":"edge","Type":"A","Value":"192.0.2.12","TTL":600}}`, "verify"},
		{"cf.save", `{"account_id":2,"zone":"zone-1","record":"record-1","payload":{"name":"edge.example.org","type":"A","content":"192.0.2.12","ttl":1,"proxied":true}}`, "confirmed"},
		{"cf.save", `{"account_id":2,"zone":"zone-1","record":"record-1","payload":{"name":"edge.example.org","type":"A","content":"192.0.2.12","ttl":1,"proxied":false}}`, "verify"},
		{"cf.delete", `{"account_id":2,"zone":"zone-1","record":"record-1","confirmed":true}`, "verify"},
	} {
		result := check(item.action, item.in)
		expect(t, strings.Contains(result, `"fcp_verification":"`+item.want+`"`), "DNS read-back %s %s %s", item.action, item.want, result)
	}
	check("dns.save", `{"account_id":1,"record":"test-record","payload":{"RR":"edge","Type":"A","Value":"192.0.2.12","TTL":600}}`)
	check("cf.save", `{"account_id":2,"zone":"zone-1","record":"record-1","payload":{"name":"edge.example.org","type":"A","content":"192.0.2.13","ttl":1,"proxied":true}}`)
	_, err = call("cf.delete", `{"account_id":2,"zone":"zone-1","record":"record-1"}`)
	expect(t, err != nil, "record removed without confirmation")
	check("notify.channel.save", `{"name":"到期","chat_id":"-10012345","token":"123456:abcde12345abcde12345abcde12345","enabled":true}`)
	expect(t, !strings.Contains(check("notify.list", `{}`), "abcde12345"), "notification token leaked")
	must(t, clouddesk.Tick(ctx, f.db, f.svc.Key.Seed()))
}
