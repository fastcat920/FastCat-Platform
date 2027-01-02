package control_test

import (
	"strconv"
	"testing"
	"time"
)

func TestAdminQueryScope(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	run := func(sql string, values ...any) { t.Helper(); _, e := f.db.Exec(ctx, sql, values...); must(t, e) }
	run(`INSERT INTO accounts(id,email,secret,plan_id,expires) SELECT 'similar','x'||email,secret,plan_id,expires FROM accounts WHERE email=$1`, mail)
	run(`INSERT INTO orders(id,account_id,op_key,request_hash,quote,status,created,expires)
 SELECT 'o-'||id,id,'one','test','{"action":"purchase","plan":"test","months":1,"payable":100,"final":100}','paid',1,2 FROM accounts`)
	run(`INSERT INTO money_ledger(account_id,pocket,delta,after_value,event,reference,created)
 SELECT id,'balance',1,1,'deposit','o-'||id,1 FROM accounts`)
	var member int
	must(t, f.db.QueryRow(ctx, "SELECT member_no FROM accounts WHERE email=$1", mail).Scan(&member))
	query := func(path string, body, out any) {
		t.Helper()
		must(t, f.admin.Do(ctx, "POST", "/v1/admin/"+path, body, out))
	}
	criteria := func(field, value string) any {
		return map[string]any{"conditions": []map[string]string{{"field": field, "op": "=", "value": value}}}
	}
	var page struct {
		Total int
		Items []struct{ Email string }
	}
	query("orders/search", criteria("member", strconv.Itoa(member)), &page)
	expect(t, page.Total == 1 && len(page.Items) == 1 && page.Items[0].Email == mail, "member order not exact %+v", page)
	query("ledger", map[string]any{"member": member}, &page)
	expect(t, page.Total == 1, "ledger member scope %d", page.Total)
	query("ledger", map[string]any{"reference": "o-sim"}, &page)
	expect(t, page.Total == 0, "partial reference found")
	run(`INSERT INTO audit_events(id,actor,role,action,target,outcome,occurred)
 SELECT 'case-'||i,'test','manager','POST /v1/admin/site','page-'||i,'ok',now()-interval '10 seconds'+i*interval '1 millisecond' FROM generate_series(1,221)i`)
	run(`INSERT INTO refunds(reference,order_id,amount,state,created)
 SELECT 'r-'||i,'o-similar',1,CASE WHEN i=1 THEN 'preserved' ELSE 'review' END,i FROM generate_series(1,205)i`)
	query("audit/search", criteria("target", "page-1"), &page)
	expect(t, page.Total == 1, "older audit missed")
	query("refunds/search", criteria("reference", "r-1"), &page)
	expect(t, page.Total == 1, "older refund missed")
	var record int
	must(t, f.db.QueryRow(ctx, "SELECT number FROM order_numbers WHERE order_id='o-similar'").Scan(&record))
	query("refunds/search", criteria("record_no", strconv.Itoa(record)), &page)
	expect(t, page.Total == 205, "refunds missing for public order ID")
	query("refunds/search", criteria("record_no", strconv.Itoa(record+1)), &page)
	expect(t, page.Total == 0, "refunds returned for another order")
	query("refunds/search", map[string]int{"offset": 200}, &page)
	expect(t, page.Total == 205 && len(page.Items) == 5, "wrong last page %d %d", page.Total, len(page.Items))
	run(`INSERT INTO operation_alerts(id,kind,object,level,opened) SELECT 'test-'||i,'line','line-'||i,'warning',i FROM generate_series(1,51)i`)
	var summary struct{ Issues, Tasks []struct{ Total int } }
	query("workbench", map[string]int64{"from": time.Now().Unix() - 86400, "until": time.Now().Unix() + 60}, &summary)
	expect(t, len(summary.Issues) == 50 && summary.Issues[0].Total >= 51, "truncated alert count")
	expect(t, len(summary.Tasks) == 200 && summary.Tasks[0].Total >= 221, "truncated task count")
	employee, _ := f.staffAccount(t, "support", "support")
	for _, p := range []string{"audit/search", "refunds/search", "orders/search", "ledger"} {
		expect(t, employee.Do(ctx, "POST", "/v1/admin/"+p, map[string]int{}, nil) != nil, "staff read %s", p)
	}
}
