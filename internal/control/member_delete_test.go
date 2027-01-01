package control_test

import (
	"errors"
	"strconv"
	"testing"
	"time"

	"fastcat.local/platform/api"
)

func memberForDelete(t *testing.T, f *fixture, filter api.MemberFilter) api.MemberInfo {
	t.Helper()
	var page api.MemberPage
	must(t, f.admin.Do(t.Context(), "POST", "/v1/admin/members/search", filter, &page))
	expect(t, len(page.Members) == 1, "expected one member, got %d", len(page.Members))
	return page.Members[0]
}
func deleteRequest(v api.MemberInfo) map[string]any {
	return map[string]any{"revision": v.Revision, "confirm_id": strconv.FormatInt(v.Number, 10), "reason": "duplicate account"}
}

func TestMemberDelete(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	manager, admin := f.staffAccount(t, "leader", "manager")
	operator, _ := f.staffAccount(t, "operator", "operator")
	_, staff := f.staffAccount(t, "seat", "support")
	c := f.device(t)
	_, err := c.Login(ctx, mail, pass, "device")
	must(t, err)
	user := memberForDelete(t, f, api.MemberFilter{Query: mail})
	path := "/v1/admin/members/" + user.ID + "/delete"
	remove := func() error { return manager.Do(ctx, "POST", path, deleteRequest(user), nil) }
	expect(t, operator.Do(ctx, "POST", path, deleteRequest(user), nil) != nil, "operator deleted account")
	for _, target := range []api.Staff{admin, staff} {
		member := memberForDelete(t, f, api.MemberFilter{Query: target.Email})
		expect(t, manager.Do(ctx, "POST", "/v1/admin/members/"+member.ID+"/delete", deleteRequest(member), nil) != nil, "deleted privileged account")
	}
	for k, v := range map[string]any{"confirm_id": "0", "revision": user.Revision + 1, "reason": "   "} {
		req := deleteRequest(user)
		req[k] = v
		expect(t, manager.Do(ctx, "POST", path, req, nil) != nil, "accepted bad %s", k)
	}
	for _, check := range []struct{ setup, clear string }{
		{"UPDATE accounts SET balance=1 WHERE id=$1", "UPDATE accounts SET balance=0 WHERE id=$1"},
		{`INSERT INTO orders(id,account_id,op_key,request_hash,quote,status,created,expires)
 VALUES('delete-order',$1,'test','test','{"kind":"first","months":1,"payable":100}'::jsonb,'pending',1,100)`,
			"UPDATE orders SET status='cancelled' WHERE account_id=$1"},
		{`INSERT INTO withdrawals(id,account_id,op_key,request_hash,amount,method,destination,status,created)
 VALUES('delete-withdrawal',$1,'test','test',1000,'manual','100000','approved',1)`,
			`INSERT INTO payout_events(withdrawal,revision,stage,actor,note,receipt,recorded)
 SELECT id,1,'paid','test','test','paid-1',2 FROM withdrawals WHERE account_id=$1`},
	} {
		noticeExec(t, f, check.setup, user.ID)
		expect(t, errors.Is(remove(), api.Error{Code: "unsettled"}), "unsettled guard missing for %s", check.setup)
		noticeExec(t, f, check.clear, user.ID)
	}
	must(t, c.Do(ctx, "GET", "/v1/account", nil, nil))
	must(t, remove())
	expect(t, remove() != nil, "deleted twice")
	expect(t, c.Do(ctx, "GET", "/v1/account", nil, nil) != nil, "session still works")
	_, err = c.Login(ctx, mail, pass, "device")
	expect(t, err != nil, "deleted credentials still work")
	noticeCount(t, f, "SELECT count(*) FROM accounts WHERE id=$1 AND suspended AND closed_at>0 AND deleted_at>0 AND email<>$2 AND plan_id='未开通'", 1, user.ID, mail)
	noticeCount(t, f, "SELECT count(*) FROM devices WHERE account_id=$1 AND NOT revoked", 0, user.ID)
	noticeCount(t, f, "SELECT count(*) FROM orders WHERE account_id=$1", 1, user.ID)
	noticeCount(t, f, "SELECT count(*) FROM withdrawals WHERE account_id=$1", 1, user.ID)
	noticeCount(t, f, `SELECT count(*) FROM audit_events WHERE target=$1 AND action='POST /v1/admin/members/{id}/delete' AND outcome='ok' AND reason='duplicate account'`, 1, user.ID)
	var summary struct {
		Accounts int64 `json:"accounts"`
	}
	must(t, manager.Do(ctx, "GET", "/v1/admin/summary", nil, &summary))
	expect(t, summary.Accounts == 2, "deleted member included in overview")
	var page api.MemberPage
	must(t, manager.Do(ctx, "POST", "/v1/admin/members/search", api.MemberFilter{State: "closed"}, &page))
	expect(t, len(page.Members) == 0, "deleted member included in closed filter")
	var count struct {
		Total int64 `json:"total"`
	}
	must(t, manager.Do(ctx, "POST", "/v1/admin/members/search", map[string]any{"count_only": true}, &count))
	expect(t, count.Total == 2, "wrong bulk count: %d", count.Total)
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/accounts", api.NewAccount{Email: mail, Password: pass, Plan: "test", Expires: time.Now().Add(time.Hour).Unix()}, nil))
	replacement := memberForDelete(t, f, api.MemberFilter{Query: mail})
	expect(t, replacement.ID != user.ID && replacement.Number != user.Number, "old identity reused")
}

func TestAdminCannotCloseMember(t *testing.T) {
	f := newFixture(t, time.Minute)
	manager, _ := f.staffAccount(t, "leader", "manager")
	user := memberForDelete(t, f, api.MemberFilter{Query: mail})
	err := manager.Do(t.Context(), "POST", "/v1/admin/members/batch", map[string]any{
		"action": "close", "reason": "legacy admin action",
		"members": []map[string]any{{"id": user.ID, "revision": user.Revision}},
	}, nil)
	expect(t, err != nil, "legacy admin close was accepted")
	noticeCount(t, f, "SELECT count(*) FROM accounts WHERE id=$1 AND closed_at=0 AND deleted_at=0 AND NOT suspended", 1, user.ID)
}

func TestMemberDeleteClosedAndSuspended(t *testing.T) {
	for _, state := range []string{"closed", "suspended"} {
		t.Run(state, func(t *testing.T) {
			f := newFixture(t, time.Minute)
			ctx := t.Context()
			if state == "closed" {
				c := f.device(t)
				_, e := c.Login(ctx, mail, pass, "device")
				must(t, e)
				must(t, c.Do(ctx, "POST", "/v1/account/close", api.CloseAccount{Password: pass, Confirm: true}, nil))
			} else {
				noticeExec(t, f, "UPDATE accounts SET suspended=true WHERE email=$1", mail)
			}
			user := memberForDelete(t, f, api.MemberFilter{State: state})
			must(t, f.admin.Do(ctx, "POST", "/v1/admin/members/"+user.ID+"/delete", deleteRequest(user), nil))
			noticeCount(t, f, "SELECT count(*) FROM accounts WHERE deleted_at=0", 0)
			if state == "closed" {
				noticeCount(t, f, "SELECT count(*) FROM accounts WHERE email=$1", 1, user.Email)
			}
		})
	}
}

func TestMemberDeleteConcurrentWithHistory(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	user := memberForDelete(t, f, api.MemberFilter{Query: mail})
	noticeExec(t, f, `INSERT INTO orders(id,account_id,op_key,request_hash,quote,status,created,expires)
 VALUES('settled-order',$1,'purchase','test','{"plan":"test","payable":100}'::jsonb,'paid',1,2)`, user.ID)
	noticeExec(t, f, `INSERT INTO money_ledger(account_id,pocket,delta,after_value,event,reference,created)
 VALUES($1,'balance',100,100,'manual_adjust','credit',1),($1,'balance',-100,0,'purchase','settled-order',2)`, user.ID)
	// Two independent confirmations must commit exactly one deletion.
	path := "/v1/admin/members/" + user.ID + "/delete"
	results := make(chan error, 2)
	for range 2 {
		go func() {
			admin := f.admin
			results <- admin.Do(ctx, "POST", path, deleteRequest(user), nil)
		}()
	}
	a, b := <-results, <-results
	expect(t, (a == nil) != (b == nil), "expected a single successful deletion: %v / %v", a, b)
	noticeCount(t, f, "SELECT count(*) FROM audit_events WHERE target=$1 AND action='POST /v1/admin/members/{id}/delete' AND outcome='ok'", 1, user.ID)
	var history struct {
		Total int
		Rows  []struct {
			Email string
			Order string `json:"order_id"`
			Delta int
		}
	}
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/ledger", map[string]string{"reference": "settled-order", "source": "order"}, &history))
	expect(t, history.Total == 1 && len(history.Rows) == 1 && history.Rows[0].Order == "settled-order" && history.Rows[0].Delta == -100 && history.Rows[0].Email != mail, "anonymous order ledger lost")
}
