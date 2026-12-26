package control_test

import (
	"fastcat.local/platform/sdk/client"
	"testing"
	"time"
)

func TestAnnouncementAudience(t *testing.T) {
	f := newFixture(t, time.Hour)
	ctx := t.Context()
	f.publish(t, "127.0.0.1:40405")
	noticeExec(t, f, "INSERT INTO access_groups(id,name) VALUES('north','亚洲'),('alt','备用')")
	noticeExec(t, f, "INSERT INTO access_plans(group_id,plan_id)VALUES('north','test')")
	c := annWeb(t, f)
	phone := annDevice(t, f, "android")
	laptop := annDevice(t, f, "linux")
	now := time.Now().Unix()
	var choices map[string][]struct{ ID string }
	must(t, f.admin.Do(ctx, "GET", annPath+"/options", nil, &choices))
	expect(t, len(choices["plans"]) >= 1 && len(choices["groups"]) == 2 && len(choices["nodes"]) == 1, "bad options")
	preview := func(p annMap, n, devices int) {
		t.Helper()
		var v struct{ Accounts, Devices int }
		must(t, f.admin.Do(ctx, "POST", annPath+"/preview", p, &v))
		expect(t, v.Accounts == n && v.Devices == devices, "audience %+v", v)
	}
	get := func(device client.Client, id string, want int) {
		t.Helper()
		var items []annMap
		must(t, device.Do(ctx, "GET", annAccount+"/"+id, nil, &items))
		expect(t, len(items) == want, "signed visibility %s got %d", id, len(items))
	}
	inbox := func(device client.Client, id string, want bool) {
		t.Helper()
		var resp struct{ Items []struct{ Resource string } }
		must(t, device.Do(ctx, "GET", annInbox, nil, &resp))
		found := false
		for _, item := range resp.Items {
			if item.Resource == id {
				found = true
			}
		}
		expect(t, found == want, "inbox %s", id)
	}
	a := initialAnn("target")
	p := annMap{"level": "important", "member": true, "app": true, "segment": "active", "plans": []string{"test"}, "groups": []string{"north"}, "nodes": []string{"direct"}}
	a["policy"] = p
	preview(p, 1, 2)
	saveAnn(t, f, a, "publish")
	issue(t, f, now+2)
	get(c, "target", 1)
	get(phone, "target", 1)
	inbox(laptop, "target", true)
	var pub []annMap
	for _, url := range []string{annPublic, annPublic + "/target", "/v1/public/content"} {
		must(t, c.Do(ctx, "GET", url, nil, &pub))
		for _, item := range pub {
			expect(t, item["id"] != "target", "private data leaked")
		}
	}
	noticeExec(t, f, "INSERT INTO account_access(account_id,group_id) SELECT id,'alt' FROM accounts WHERE email=$1", mail)
	preview(p, 0, 0)
	get(c, "target", 0)
	inbox(phone, "target", false)
	p["groups"] = []string{"alt"}
	preview(p, 0, 0)
	noticeExec(t, f, "INSERT INTO access_lines(group_id,line_id) VALUES('alt','direct')")
	preview(p, 1, 2)
	p["segment"] = "expired"
	preview(p, 0, 0)
	noticeExec(t, f, "UPDATE accounts SET expires=$1 WHERE email=$2", now-100, mail)
	preview(p, 1, 2)
	for _, bad := range []annMap{{"site": true, "plans": []string{"test"}}, {"member": true, "nodes": []string{"missing"}}, {"member": true, "plans": []string{"test", "test"}}, {"member": true, "groups": []string{"ghost"}}, {"app": true, "minVersion": "1.7"}, {"app": true, "minVersion": "1.12.2", "maxVersion": "1.11.9"}, {"site": true, "minBuild": 1}, {"app": true, "minBuild": 4, "maxBuild": 1}, {"app": true, "member": true, "minVersion": "0.1.0"}} {
		bad["level"] = "normal"
		unsafe := initialAnn("unsafe")
		unsafe["policy"] = bad
		expect(t, f.admin.Do(ctx, "POST", annPath, annMap{"action": "publish", "article": unsafe}, nil) != nil, "invalid policy %v", bad)
	}
}
func TestAnnouncementVersionGate(t *testing.T) {
	f := newFixture(t, time.Hour)
	ctx := t.Context()
	c := annWeb(t, f)
	phone := annDevice(t, f, "android")
	other := annDevice(t, f, "ios")
	a := initialAnn("buildfix")
	a["policy"] = annMap{"app": true, "level": "important", "minVersion": "1.9.0", "maxVersion": "1.10.2", "minBuild": 7, "maxBuild": 10, "platforms": []string{"android"}}
	saved := saveAnn(t, f, a, "publish")
	sync := func(user client.Client, version string, build int64, ok bool) {
		t.Helper()
		user.Version = version
		user.Build = build
		var result struct{ Announcement *struct{ ID string } }
		must(t, user.Do(ctx, "POST", annInbox+"/sync", annMap{"platform": user.Platform, "local": true}, &result))
		expect(t, (result.Announcement != nil) == ok, "banner %q %d", version, build)
		var items []annMap
		must(t, user.Do(ctx, "GET", annAccount+"/buildfix", nil, &items))
		expect(t, (len(items) == 1) == ok, "detail %q %d", version, build)
	}
	sync(phone, "", 0, false)
	sync(phone, "1.8.9", 7, false)
	sync(phone, "1.9.0", 6, false)
	sync(phone, "1.9.0", 7, true)
	sync(phone, "1.10.2", 10, true)
	sync(other, "1.10.2", 10, false)
	issue(t, f, time.Now().Unix()+1)
	noticeCount(t, f, `SELECT count(*) FROM notification_deliveries j JOIN notification_messages m ON m.id=j.message_id WHERE m.resource='buildfix' AND j.channel='push' AND j.endpoint<>''`, 1)
	for _, blocked := range []client.Client{other, c} {
		var responseView struct{ Prompt bool }
		must(t, blocked.Do(ctx, "POST", annAccount+"/view", shown(saved), &responseView))
		expect(t, !responseView.Prompt, "wrong device alert")
		expect(t, blocked.Do(ctx, "POST", annAccount+"/receipt", shown(saved), nil) != nil, "wrong version accepted")
		var response struct{ Items []struct{ Resource string } }
		must(t, blocked.Do(ctx, "GET", annInbox, nil, &response))
		for _, msg := range response.Items {
			expect(t, msg.Resource != "buildfix", "wrong version inbox")
		}
	}
	sync(phone, "1.10.3", 10, false)
	sync(phone, "1.10.0", 11, false)
	sync(phone, "1.11.0", 8, false)
	noticeCount(t, f, "SELECT count(*) FROM announcement_receipts WHERE article='buildfix'", 0)
}
