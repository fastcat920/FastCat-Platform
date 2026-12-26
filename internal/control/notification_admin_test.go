package control_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestNoticeCenterAdministration(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	mgr, _ := f.staffAccount(t, "notices", "manager")
	agent, _ := f.staffAccount(t, "nocenter", "support")
	const url = "/v1/admin/notifications"
	type M = map[string]any
	expect(t, agent.Do(ctx, "GET", url, nil, nil) != nil, "employee accessed settings")
	var config struct {
		Policies []M
		Groups   []M
	}
	must(t, mgr.Do(ctx, "GET", url, nil, &config))
	expect(t, len(config.Policies) > 30, "empty catalog")
	policy := M{"kind": "order.paid", "rule": M{"enabled": true, "channels": []string{"inbox", "mail"}, "mode": "unread", "delay": 60}}
	must(t, mgr.Do(ctx, "POST", url+"/rule", policy, nil))
	expect(t, mgr.Do(ctx, "POST", url+"/rule", policy, nil) != nil, "stale revision")
	expect(t, agent.Do(ctx, "POST", url+"/rule", policy, nil) != nil, "employee changed rule")
	copy := M{"kind": "order.paid", "channel": "inbox", "language": "zh", "title": "支付通知", "body": "支付 {secret}"}
	expect(t, mgr.Do(ctx, "POST", url+"/template", copy, nil) != nil, "unsafe variable")
	copy["body"] = "支付 {amount}"
	must(t, mgr.Do(ctx, "POST", url+"/template", copy, nil))
	policy["revision"] = 1
	policy["rule"].(M)["groups"] = []int{1}
	expect(t, mgr.Do(ctx, "POST", url+"/rule", policy, nil) != nil, "user routed to group")
	must(t, mgr.Do(ctx, "POST", url+"/test", M{"kind": "order.paid", "revision": 1, "confirmed": true}, nil))
	now := time.Now().Unix()
	noticeDrain(t, f, now+2)
	var list []M
	must(t, mgr.Do(ctx, "POST", url+"/history", M{"conditions": []M{{"field": "kind", "op": "=", "value": "order.paid"}}}, &list))
	expect(t, len(list) == 2, "test delivery count")
	b, _ := json.Marshal(list)
	expect(t, !strings.Contains(string(b), "example.invalid") && !strings.Contains(string(b), "token"), "address leak")
	noticeCount(t, f, `SELECT count(*) FROM notification_messages WHERE title='[测试] 支付通知' AND body='支付 ¥18.00'`, 1)
	noticeExec(t, f, "UPDATE notification_messages SET read_at=$1 WHERE title='[测试] 支付通知'", now+10)
	noticeDrain(t, f, now+120)
	noticeCount(t, f, "SELECT count(*) FROM notification_deliveries WHERE code='READ'", 1)
	var totals []struct {
		Test           bool
		Total, Skipped int
	}
	must(t, mgr.Do(ctx, "POST", url+"/channel-summary", M{"channel": "mail", "from": now - 500, "until": now + 500}, &totals))
	expect(t, len(totals) == 1 && totals[0].Test && totals[0].Total == 1 && totals[0].Skipped == 1, "counts mixed: %+v", totals)
	expect(t, agent.Do(ctx, "POST", url+"/channel-summary", M{"channel": "mail", "from": now - 500, "until": now + 500}, nil) != nil, "employee saw channel reports")
	copy["revision"] = 1
	copy["title"] = ""
	copy["body"] = ""
	must(t, mgr.Do(ctx, "POST", url+"/template", copy, nil))
	expect(t, mgr.Do(ctx, "POST", url+"/template", copy, nil) != nil, "stale reset")
	expect(t, mgr.Do(ctx, "POST", url+"/history", M{"conditions": []M{{"field": "m.recipient", "op": "=", "value": "id"}}}, nil) != nil, "raw filter")
	first := M{"kind": "order.paid", "channel": "inbox", "language": "en", "title": "Received", "body": "Total {amount}"}
	later := M{"kind": "order.paid", "channel": "mail", "language": "en", "title": "Payment", "body": "Order {order_no}", "revision": 1}
	copies := M{"copies": []M{later, first}}
	expect(t, mgr.Do(ctx, "POST", url+"/templates", copies, nil) != nil, "accepted stale copy")
	noticeCount(t, f, "SELECT count(*) FROM notification_templates WHERE kind='order.paid' AND language='en'", 0)
	later["revision"] = 0
	expect(t, agent.Do(ctx, "POST", url+"/templates", copies, nil) != nil, "employee edited templates")
	expect(t, mgr.Do(ctx, "POST", url+"/templates", M{"copies": []M{first, first}}, nil) != nil, "duplicate channel accepted")
	must(t, mgr.Do(ctx, "POST", url+"/templates", copies, nil))
	noticeCount(t, f, "SELECT count(*) FROM notification_templates WHERE kind='order.paid' AND language='en' AND revision=1", 2)
}
