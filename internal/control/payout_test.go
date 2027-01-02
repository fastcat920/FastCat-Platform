package control_test

import (
	"strconv"
	"testing"
	"time"
)

func TestPayoutTracking(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	_, err := f.db.Exec(ctx, `INSERT INTO withdrawals(id,account_id,op_key,request_hash,amount,method,destination,status,created) SELECT x,a.id,x,'d',220,'manual','private',(CASE WHEN x='current' THEN 'requested' ELSE 'approved' END),1 FROM accounts a CROSS JOIN unnest(ARRAY['history','current','duplicate'])x WHERE email=$1`, mail)
	must(t, err)
	path := "/v1/admin/withdrawals/"
	mark := func(key, stage, ref string, rev int) error {
		return f.admin.Do(ctx, "POST", path+key+"/payment", map[string]any{"note": "checked", "stage": stage, "receipt": ref, "revision": rev, "amount": 220}, nil)
	}
	var page []struct {
		ID, Payment, Destination string
		Number                   int
		Revision                 int
		Payments                 []struct{ Receipt string }
	}
	read := func(state string) {
		t.Helper()
		must(t, f.admin.Do(ctx, "POST", path+"search", map[string]string{"state": state}, &page))
	}
	read("verify")
	expect(t, len(page) == 2 && page[0].Revision == 0 && page[0].Destination == "", "unexpected historical payment %+v", page)
	id, number := page[0].ID, page[0].Number
	must(t, f.admin.Do(ctx, "POST", path+"search", map[string]string{"search": strconv.Itoa(number)}, &page))
	expect(t, number > 0 && len(page) == 1 && page[0].ID == id, "wrong numeric withdrawal lookup")
	expect(t, mark("history", "processing", "", 0) != nil && mark("current", "processing", "", 0) != nil, "unverified payment starts")
	must(t, mark("history", "paid", "proof-12", 0))
	expect(t, mark("duplicate", "paid", "PROOF-12", 0) != nil, "reused receipt")
	must(t, f.admin.Do(ctx, "POST", path+"current", map[string]any{"approve": true, "amount": 220}, nil))
	read("waiting")
	expect(t, len(page) == 1 && page[0].Revision == 1, "missing approval event")
	employee, _ := f.staffAccount(t, "support", "support")
	expect(t, employee.Do(ctx, "POST", path+"current/payment", map[string]any{"stage": "processing", "revision": 1, "amount": 220}, nil) != nil, "staff can pay")
	must(t, mark("current", "processing", "", 1))
	var payee struct{ Destination string }
	must(t, f.admin.Do(ctx, "GET", path+"current", nil, &payee))
	expect(t, payee.Destination == "private", "processing reviewer")
	expect(t, employee.Do(ctx, "GET", path+"current", nil, &payee) != nil, "staff saw payment account")
	expect(t, mark("current", "processing", "", 1) != nil, "stale operation")
	must(t, mark("current", "verify", "", 2))
	must(t, mark("current", "waiting", "", 3))
	must(t, mark("current", "processing", "", 4))
	expect(t, mark("current", "paid", "", 5) != nil, "missing receipt")
	must(t, mark("current", "paid", "proof-99", 5))
	expect(t, f.admin.Do(ctx, "GET", path+"current", nil, &payee) != nil, "paid account exposed")
	expect(t, mark("current", "waiting", "", 6) != nil, "paid reverted")
	read("paid")
	expect(t, len(page) == 2 && len(page[0].Payments) == 6 && page[0].Payments[0].Receipt == "proof-99", "incorrect tracking %+v", page)
	var count int
	must(t, f.db.QueryRow(ctx, "SELECT count(*) FROM money_ledger WHERE reference IN ('history','current','duplicate')").Scan(&count))
	expect(t, count == 0, "tracking mutated funds")
}
