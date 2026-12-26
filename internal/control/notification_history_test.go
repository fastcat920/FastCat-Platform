package control_test

import (
	"testing"
	"time"
)

func TestNoticeGroupedDeliveryHistory(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	const path = "/v1/admin/notifications/history"
	noticeExec(t, f, `WITH events AS (
INSERT INTO notification_events(kind,ref,target,created,due) SELECT 'announcement.important','article/'||n,u::text,1,1 FROM generate_series(1,55) n CROSS JOIN generate_series(1,3) u RETURNING id,ref,target
), messages AS (
INSERT INTO notification_messages(event_id,recipient,ann_round,audience,title,body,destination,resource,visible,language,created)
SELECT id,target,split_part(ref,'/',2)::bigint,'user','sample','for test','inbox','article',true,'zh',2 FROM events RETURNING id
)
INSERT INTO notification_deliveries(message_id,channel,mode,state,due,updated) SELECT id,ch,'unread',CASE WHEN ch='inbox' THEN 'accepted' ELSE 'queued' END,2,2 FROM messages CROSS JOIN unnest(ARRAY['inbox','mail']) ch`)
	type entry struct{ ID, Event, Recipients, Deliveries, Accepted int64 }
	req := map[string]any{"grouped": true, "conditions": []map[string]string{{"field": "article", "op": "=", "value": "article"}}}
	var rows []entry
	must(t, f.admin.Do(ctx, "POST", path, req, &rows))
	expect(t, len(rows) == 51 && rows[0].Deliveries == 6 && rows[0].Recipients == 3 && rows[0].Accepted == 3, "group after pagination or lost recipients: %d", len(rows))
	first := rows[0]
	req["before"] = rows[49].ID
	must(t, f.admin.Do(ctx, "POST", path, req, &rows))
	expect(t, len(rows) == 5, "group cursor returned %d", len(rows))
	must(t, f.admin.Do(ctx, "POST", path, map[string]any{"event": first.Event}, &rows))
	expect(t, len(rows) == 6, "wrong release detail %d", len(rows))
	must(t, f.admin.Do(ctx, "POST", path, map[string]any{"event": first.Event, "conditions": []map[string]string{{"field": "channel", "op": "=", "value": "mail"}}}, &rows))
	expect(t, len(rows) == 3, "channel condition ignored")
}

func TestAnnouncementDistributionRules(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	noticeExec(t, f, `INSERT INTO notification_rules VALUES('announcement.important',1,'{"enabled":true,"channels":["inbox","mail"],"mode":"parallel"}',0)`)
	var out struct {
		Channels       []string
		Enabled, Saved bool
	}
	request := map[string]any{"app": true, "level": "important", "channels": []string{"mail", "push"}}
	must(t, f.admin.Do(ctx, "POST", annPath+"/distribution", request, &out))
	expect(t, out.Enabled && out.Saved && len(out.Channels) == 2 && out.Channels[1] == "mail", "channel restriction %+v", out)
	noticeCount(t, f, "SELECT count(*) FROM notification_events WHERE kind='announcement.important'", 0)
}
