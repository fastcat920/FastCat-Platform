package control_test

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	"os"
	"strings"
	"testing"
	"time"
)

func TestNoticeOpsMonitoring(t *testing.T) {
	f := newFixture(t, time.Minute)
	mgr, _ := f.staffAccount(t, "monitoring", "manager")
	agent, _ := f.staffAccount(t, "monitorstaff", "support")
	ctx := t.Context()
	type M = map[string]any
	const url = "/v1/admin/notifications/monitors"
	expect(t, agent.Do(ctx, "GET", url, nil, nil) != nil, "support could view monitors")
	var response struct {
		Settings M
		Active   []M
	}
	must(t, mgr.Do(ctx, "GET", url, nil, &response))
	c := response.Settings["config"].(M)
	expect(t, c["offline"] == float64(90), "defaults")
	c["path"] = 9
	expect(t, mgr.Do(ctx, "POST", url, response.Settings, nil) != nil, "invalid duration")
	c["path"] = 30
	must(t, mgr.Do(ctx, "POST", url, response.Settings, nil))
	expect(t, mgr.Do(ctx, "POST", url, response.Settings, nil) != nil, "stale monitor settings")
	now := time.Now().Unix()
	noticeExec(t, f, `INSERT INTO agents(id,secret_hash,scope) VALUES
 ('op-a','x','machine'),('op-b','x','machine'),('op-c','x','machine'),('op-1','x','front'),('op-2','x','front'),('op-land','x','exit');
 INSERT INTO machines(id,name,address,region,note,seen) VALUES
 ('op-a','HK1','m1.test','','',now()-interval '5 min'),('op-b','HK2','m2.test','','',now()),('op-c','SG','m3.test','','',now());
 INSERT INTO lines(id,name,address,server_name,agent_id) VALUES ('op-line','SG1','opaque','opaque','op-land'),('op-share','SG2','opaque','opaque','op-land');
 INSERT INTO route_jobs(id,line_id,plan,state,actor) VALUES
 ('op-job','op-line','{"input":{"mode":"forward"},"nodes":[{"id":"op-1","address":"e1.test"},{"id":"op-2","address":"e2.test"}]}','active','op'),
 ('op-alt','op-share','{"input":{"mode":"direct"}}','active','op');
 INSERT INTO machine_services(agent_id,host_id,port,transport,job,branch)VALUES
 ('op-1','op-a',40100,'udp','op-job',0),('op-2','op-b',40100,'udp','op-job',1),('op-land','op-c',30100,'udp','op-job',0);
 INSERT INTO route_service_refs(job,agent_id) VALUES ('op-alt','op-land');
 INSERT INTO agent_status(agent_id,desired,applied,healthy,seen)SELECT id,1,1,true,now() FROM agents WHERE id IN ('op-1','op-2','op-land') ON CONFLICT(agent_id) DO UPDATE SET desired=1,applied=1,healthy=true,seen=now()`)
	noticeExec(t, f, `INSERT INTO machine_samples(host_id,bucket,cpu,ram,disk,rx,tx,tcp)
 SELECT 'op-b',$1::bigint/60-i,95,20,74,10,10,0 FROM generate_series(0,4)i`, now)
	scan := func(at int64) { t.Helper(); must(t, f.svc.ScanOpsNotices(ctx, at)); noticeDrain(t, f, at+1) }
	count := func(k string, n int) {
		t.Helper()
		noticeCount(t, f, `SELECT count(*) FROM notification_events WHERE kind=$1 AND fields->>'resource' LIKE 'op-%'`, n, "ops."+k)
	}
	scan(now)
	count("server", 1)
	count("resource", 1)
	count("entry", 0)
	count("node", 0)
	scan(now + 32)
	scan(now + 32)
	count("entry", 1)
	count("server", 1)
	count("node", 0)
	must(t, mgr.Do(ctx, "GET", url, nil, &response))
	expect(t, len(response.Active) >= 3, "active incidents")
	noticeExec(t, f, `UPDATE machines SET seen=now()+interval '15 seconds' WHERE id='op-a'`)
	scan(now + 34)
	count("recovered", 0)
	scan(now + 56)
	count("recovered", 2)
	noticeExec(t, f, `UPDATE agent_status SET healthy=false WHERE agent_id='op-land'`)
	scan(now + 60)
	scan(now + 92)
	count("node", 1)
	noticeCount(t, f, "SELECT count(*) FROM notification_events WHERE kind='ops.node' AND fields->>'count'='2'", 1)
	noticeExec(t, f, `INSERT INTO route_jobs(id,line_id,plan,state,actor)VALUES ('op-fail','op-x','{}','pending','operator');
 UPDATE route_jobs SET state='failed' WHERE id='op-fail'; UPDATE route_jobs SET state='failed' WHERE id='op-fail'`)
	count("upgrade", 1)
}
func saveCloudFixture(t *testing.T, f *fixture, doc string) {
	t.Helper()
	mac := hmac.New(sha256.New, f.svc.Key.Seed())
	mac.Write([]byte("fastcat.cloud.v1/document"))
	block, err := aes.NewCipher(mac.Sum(nil))
	must(t, err)
	box, err := cipher.NewGCMWithRandomNonce(block)
	must(t, err)

	state := box.Seal(nil, nil, []byte(doc), []byte("cloud_desk/v1"))
	noticeExec(t, f, "UPDATE cloud_desk SET state=$1", state)
}
func TestNoticeOpsCertificate(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	f.staffAccount(t, "certmonitor", "manager")
	now := time.Now().Unix()
	save := func(doc string) { saveCloudFixture(t, f, doc) }
	save(`{"certificates":[{"id":9,"domain":"example.invalid","expires":1,"channel_id":13}]}`)
	noticeExec(t, f, `INSERT INTO notification_rules VALUES ('ops.certificate',1,'{"enabled":true,"channels":["inbox","telegram"],"groups":[13]}',0)`)
	must(t, f.svc.ScanCertNotices(ctx, now))
	noticeDrain(t, f, now+1)
	noticeCount(t, f, "SELECT count(*) FROM notification_events WHERE kind='ops.certificate'", 1)
	noticeCount(t, f, "SELECT count(*) FROM notification_messages WHERE recipient='group:13'", 0)
	var ref struct {
		Days     int
		Incident string
	}
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/cloud-references", map[string]any{"domains": []string{"example.invalid"}, "certificate": 9}, &ref))
	expect(t, ref.Days == 14 && strings.HasPrefix(ref.Incident, "incident-"), "missed certificate incident %+v", ref)

	save(`{"certificates":[]}`)
	must(t, f.svc.ScanCertNotices(ctx, now+35))
	must(t, f.svc.ScanCertNotices(ctx, now+77))
	noticeCount(t, f, "SELECT count(*) FROM notification_events WHERE kind='ops.recovered'", 0)
}
func TestNoticeOpsProvider(t *testing.T) {
	flag := mockCloud(t)
	must(t, os.WriteFile(flag, []byte("monitor"), 0600))
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	type M = map[string]any
	const url = "/v1/admin/notifications/monitors"
	must(t, f.admin.Do(ctx, "POST", cloudDesk+"account-save", M{"name": "mock provider", "provider": "aliyun", "key": "mock-id", "secret": "mock-secret"}, nil))
	var v struct {
		Settings M
		Accounts []M
	}
	must(t, f.admin.Do(ctx, "GET", url, nil, &v))
	if len(v.Accounts) != 1 {
		t.Fatal("account not available")
	}
	account := v.Accounts[0]["id"]
	now := time.Now().Unix()
	must(t, f.svc.ScanCloudNotices(ctx, now))
	noticeCount(t, f, "SELECT count(*) FROM notification_schedules WHERE name LIKE 'cloud/%'", 0)
	c := v.Settings["config"].(M)
	c["watches"] = []M{{"account": account, "region": "cn-hangzhou"}, {"account": account, "gtm": true}}
	must(t, f.admin.Do(ctx, "POST", url, v.Settings, nil))
	must(t, f.svc.ScanCloudNotices(ctx, now+1))
	must(t, f.svc.ScanCloudNotices(ctx, now+55))
	noticeCount(t, f, "SELECT count(*) FROM notification_events WHERE kind='ops.gtm' AND fields->>'resource'='address-fixture'", 1)
	noticeCount(t, f, "SELECT count(*) FROM notification_events WHERE kind='ops.cloud' AND fields->>'resource'='i-test'", 1)
	var payload string
	must(t, f.db.QueryRow(ctx, "SELECT fields::text FROM notification_events WHERE kind='ops.cloud'").Scan(&payload))
	expect(t, !strings.Contains(payload, "mock-secret") && !strings.Contains(payload, "192.0.2."), "sensitive resource details")
}
