package control_test

import (
	"fmt"
	"testing"
	"time"
)

func TestCombinedIncidents(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	type obj = map[string]any
	run := func(sql string) { t.Helper(); _, err := f.db.Exec(ctx, sql); must(t, err) }
	run(`INSERT INTO operation_alerts(id,kind,object,level,opened) VALUES ('old-1','agent','machine-1','critical',50),('old-2','line','node-2','critical',51);
 INSERT INTO notification_incidents(source,kind,subject,name,resource,opened,raised,observed) VALUES
 ('network','ops.server','machine-1','主机','machine-1',40,52,53),
 ('network','ops.node','line/node-2','节点','node-2',41,52,53),
 ('network','ops.entry','node-3','入口','node-3',42,52,53),
 ('cert','ops.certificate','cert/1','证书','cert-1',45,52,53),
 ('cloud/1/true/zone/','ops.gtm','instance-4','调度','instance-4',49,52,53),
 ('network','ops.entry','node-4','观察中','node-4',49,0,53);
 INSERT INTO notification_events(kind,ref,target,fields) SELECT kind,'issue/'||id,'','{}' FROM notification_incidents WHERE raised>0;`)
	type issue struct {
		ID, Kind, State, Actor        string
		Active, Legacy                bool
		Notices                       []obj
		Incident                      int64
		Acknowledged, Resolved, Total int
	}
	var page struct {
		Total int
		Items []issue
	}
	search := func(filter obj) {
		t.Helper()
		must(t, f.admin.Do(ctx, "POST", "/v1/admin/alerts/search", filter, &page))
	}
	search(obj{})
	expect(t, page.Total == 5, "duplicates %+v", page)
	var summary struct{ Issues []issue }
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/workbench", obj{"from": time.Now().Unix() - 86400, "until": time.Now().Unix() + 60}, &summary))
	expect(t, len(summary.Issues) == 5 && summary.Issues[0].Total == 5, "different workbench %+v", summary)
	var entry string
	for _, r := range page.Items {
		expect(t, r.Incident > 0 && r.Active && r.State == "new", "bad issue %+v", r)
		if r.Kind == "entry" {
			entry = r.ID
		}
		var detail issue
		must(t, f.admin.Do(ctx, "GET", fmt.Sprintf("/v1/admin/alerts/incident-%d", r.Incident), nil, &detail))
		expect(t, detail.ID == r.ID && len(detail.Notices) == 1, "alias delivery %+v", detail)
	}
	for _, id := range []string{"old-1", entry} {
		must(t, f.admin.Do(ctx, "POST", "/v1/admin/alerts/"+id+"/ack", obj{}, nil))
		var v issue
		must(t, f.admin.Do(ctx, "GET", "/v1/admin/alerts/"+id, nil, &v))
		expect(t, v.Active && v.Acknowledged > 0 && v.Actor != "" && v.State == "ack", "ack %+v", v)
	}
	run("UPDATE operation_alerts SET resolved=80 WHERE id='old-1'")
	var v issue
	must(t, f.admin.Do(ctx, "GET", "/v1/admin/alerts/old-1", nil, &v))
	expect(t, v.Active, "closed before network recovery")
	run(`UPDATE notification_incidents SET closed=90,recovered=true WHERE kind='ops.server';
 UPDATE notification_incidents SET closed=91 WHERE kind='ops.entry';
 INSERT INTO operation_alerts(id,kind,object,level,opened) VALUES ('old-3','agent','machine-1','critical',100);
 INSERT INTO operation_alerts(id,kind,object,level,opened,resolved) SELECT 'batch-'||i,'line','history-'||i,'warning',i,i+10 FROM generate_series(1,501)i`)
	search(obj{"conditions": []obj{{"field": "active", "op": "=", "value": "true"}}})
	expect(t, page.Total == 4, "wrong open count %d", page.Total)
	search(obj{"conditions": []obj{{"field": "state", "op": "=", "value": "closed"}}})
	expect(t, page.Total == 1 && page.Items[0].ID == entry, "withdrawn counted as recovered")
	search(obj{"offset": 500})
	expect(t, page.Total == 507 && len(page.Items) == 7, "truncated history")
	expect(t, f.admin.Do(ctx, "POST", "/v1/admin/alerts/old-1/ack", obj{}, nil) != nil, "acknowledged resolved alert")
	emp, _ := f.staffAccount(t, "support", "support")
	expect(t, emp.Do(ctx, "POST", "/v1/admin/alerts/search", obj{}, nil) != nil && emp.Do(ctx, "GET", "/v1/admin/alerts/old-1", nil, nil) != nil, "staff alert access")
}
