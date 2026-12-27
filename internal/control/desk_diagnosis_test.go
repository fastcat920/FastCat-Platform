package control_test

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"fastcat.local/platform/api"
)

func TestDeskVPNDiagnosis(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	seat, staff := f.staffAccount(t, "vpncheck", "support")
	user, other := f.device(t), f.device(t)
	_, err := user.Login(ctx, mail, pass, "first")
	must(t, err)
	var th api.Thread
	must(t, user.Do(ctx, "POST", "/v1/support/open", nil, &th))
	must(t, user.Do(ctx, "POST", "/v1/support/send", api.ChatPost{Thread: th.ID, Key: "q", Text: "无法连接"}, nil))
	base := "/v1/admin/support/" + th.ID + "/"
	must(t, seat.Do(ctx, "POST", base+"claim", nil, nil))
	consent := func(scope string, seconds int64) error {
		return user.Do(ctx, "POST", "/v1/support/consent", api.Consent{Thread: th.ID, Owner: staff.ID, Scope: scope, Seconds: seconds}, nil)
	}
	for _, scope := range []string{"diagnose", "refresh"} {
		expect(t, consent(scope, 301) != nil, "long grant accepted for %s", scope)
		expect(t, seat.Do(ctx, "POST", base+scope, nil, nil) != nil, "missing consent accepted")
	}
	must(t, consent("diagnose", 300))
	expect(t, seat.Do(ctx, "POST", base+"refresh", nil, nil) != nil, "read grant allowed refresh")
	expect(t, seat.Do(ctx, "POST", base+"diagnose", map[string]string{"account": "someone"}, nil) != nil, "arbitrary input accepted")
	noticeExec(t, f, `INSERT INTO orders(id,account_id,op_key,request_hash,quote,status,created,expires)
 SELECT 'private-id',id,'private-key','hash','{}','pending',1,2 FROM accounts WHERE email=$1`, mail)
	diagnose := func(issue string, checkOrder bool) api.ServiceReport {
		t.Helper()
		var raw json.RawMessage
		must(t, seat.Do(ctx, "POST", base+"diagnose", nil, &raw))
		for _, private := range []string{mail, "127.0.0.1", "example.com", "香港直连", "private-id", "private-key", user.Token, th.ID, staff.ID} {
			expect(t, !bytes.Contains(raw, []byte(private)), "diagnosis leaked %s", private)
		}
		var r api.ServiceReport
		must(t, json.Unmarshal(raw, &r))
		expect(t, r.Issue == issue && r.Finding != "" && r.Advice != "" && r.Reply != "" && r.AuthorizedUntil > r.CheckedAt && r.AuthorizedUntil-r.CheckedAt <= 300, "bad diagnosis %+v", r)
		expect(t, bytes.Contains(raw, []byte("last_order")) == checkOrder && (!checkOrder || r.LastOrder == "expired"), "order scope %+v", r)
		return r
	}
	diagnose("no_authorized_line", true)
	f.publish(t, "127.0.0.1:5532")
	noticeExec(t, f, "UPDATE accounts SET used=128,bonus_bytes=256,reset_at=$2 WHERE email=$1", mail, time.Now().Unix()+600)
	r := diagnose("ok", true)
	expect(t, r.Available == 1 && r.Lines == 1 && r.Enabled == 1 && r.Remaining == (1<<30)+128 && r.ResetAt > 0, "client summary %+v", r)
	noticeExec(t, f, "UPDATE notification_duty SET capabilities='{diagnose}' WHERE staff_id=$1", staff.ID)
	noticeExec(t, f, "UPDATE lines SET enabled=false WHERE id='direct'")
	diagnose("disabled_lines", false)
	noticeExec(t, f, "UPDATE lines SET enabled=true WHERE id='direct'")
	noticeExec(t, f, "UPDATE agents SET enabled=false WHERE id='exit'")
	diagnose("temporarily_unavailable", false)
	noticeExec(t, f, "UPDATE agents SET enabled=true WHERE id='exit'")
	noticeExec(t, f, "UPDATE accounts SET used=(1<<30)+256 WHERE email=$1", mail)
	r = diagnose("quota_exhausted", false)
	expect(t, r.Remaining == 0 && r.Available == 0, "exhausted account had lines")
	noticeExec(t, f, "UPDATE accounts SET used=0,expires=1 WHERE email=$1", mail)
	diagnose("expired", false)
	noticeExec(t, f, "UPDATE accounts SET plan_id='未开通',expires=0 WHERE email=$1", mail)
	r = diagnose("no_plan", false)
	expect(t, r.Quota == 0 && r.ResetAt == 0, "placeholder quota exposed")
	noticeExec(t, f, "UPDATE accounts SET plan_id='test',expires=$2 WHERE email=$1", mail, time.Now().Unix()+3600)
	_, err = other.Login(ctx, mail, pass, "second")
	must(t, err)
	diagnose("device_limit", false)
	must(t, consent("diagnose", 0))
	expect(t, seat.Do(ctx, "POST", base+"diagnose", nil, nil) != nil, "revoked grant accepted")
	must(t, consent("refresh", 300))
	expect(t, seat.Do(ctx, "POST", base+"refresh", map[string]string{"url": "invalid"}, nil) != nil, "arbitrary command accepted")
	must(t, seat.Do(ctx, "POST", base+"refresh", nil, nil))
	var first, second api.Thread
	must(t, user.Do(ctx, "GET", "/v1/support/status", nil, &first))
	must(t, consent("refresh", 300))
	must(t, seat.Do(ctx, "POST", base+"refresh", nil, nil))
	must(t, user.Do(ctx, "GET", "/v1/support/status", nil, &second))
	expect(t, first.RefreshID != "" && first.RefreshID == second.RefreshID && first.RefreshUntil == second.RefreshUntil, "refresh replay replaced pending grant")
	expect(t, other.Do(ctx, "POST", "/v1/support/consent", api.Consent{Thread: th.ID, Owner: staff.ID, Scope: "refresh", Seconds: 300}, nil) != nil, "device took over a pending grant")
	must(t, consent("diagnose", 300))
	expect(t, diagnose("device_limit", false).RefreshState == "等待设备确认", "pending")
	ack := api.Code{Code: first.RefreshID}
	expect(t, other.Do(ctx, "POST", "/v1/support/refreshed", ack, nil) != nil, "wrong device acknowledged")
	must(t, user.Do(ctx, "POST", "/v1/support/refreshed", ack, nil))
	expect(t, diagnose("device_limit", false).RefreshState == "设备已确认刷新", "ack")
	must(t, consent("diagnose", 0))
	expect(t, user.Do(ctx, "POST", "/v1/support/refreshed", ack, nil) != nil && seat.Do(ctx, "POST", base+"refresh", nil, nil) != nil, "grant reused")
	noticeExec(t, f, "UPDATE notification_duty SET capabilities='{}' WHERE staff_id=$1", staff.ID)
	expect(t, consent("diagnose", 300) != nil && consent("refresh", 300) != nil, "seat without diagnosis accepted credentials")
}
