package control_test

import (
	"fmt"
	"testing"

	"fastcat.local/platform/api"
)

func TestFCBoardSignupSkipsRetainedNumbers(t *testing.T) {
	f := migrationFixture(t)
	ctx := t.Context()
	_, err := f.db.Exec(ctx, `INSERT INTO accounts(id,email,secret,plan_id,expires,member_no)
 SELECT 'local-'||n,'local-'||n||'@example.invalid','x','test',0,n FROM unnest(ARRAY[127,900000]) n`)
	must(t, err)
	x, _ := communitySnapshot(t)
	_, err = f.svc.ImportFCBoard(ctx, &x, true)
	must(t, err)
	f.svc.SignupPlan = "test"
	for _, want := range []int{126, 128, 129} {
		address := fmt.Sprintf("signup-%d@example.invalid", want)
		c := f.device(t)
		must(t, c.Do(ctx, "POST", "/v1/auth/register", api.Signup{Email: address, Password: pass}, nil))
		var got int
		must(t, f.db.QueryRow(ctx, "SELECT member_no FROM accounts WHERE email=$1", address).Scan(&got))
		if got != want {
			t.Fatalf("signup got %d want %d", got, want)
		}
	}
	countFC(t, f, "SELECT count(*) FROM accounts WHERE member_no IN (127,900000) AND id='local-'||member_no", 2)
}

func TestFCBoardNumberUpgrade(t *testing.T) {
	f := migrationFixture(t)
	ctx := t.Context()
	run := func(query string) {
		t.Helper()
		_, err := f.db.Exec(ctx, query)
		must(t, err)
	}
	// The destination's first order and the source's first order are unrelated.
	run(`INSERT INTO orders(id,account_id,op_key,request_hash,quote,status,created,expires,order_no)
 SELECT 'existing',id,'purchase','x','{}','cancelled',1,2,'merchant-1' FROM accounts WHERE member_no=1`)
	x, _ := communitySnapshot(t)
	x.Source = "fcboard-data-12345"
	_, err := f.svc.ImportFCBoard(ctx, &x, true)
	must(t, err)
	countFC(t, f, "SELECT number FROM order_numbers WHERE order_id='existing'", 4)
	countFC(t, f, "SELECT count(*) FROM order_numbers n JOIN fcboard_orders o USING(order_id) WHERE n.number=o.legacy_id", 3)
	var page struct {
		Items []struct {
			Record int64 `json:"record_no"`
			api.Order
		}
	}
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/orders/search", map[string]any{
		"conditions": []map[string]string{{"field": "record_no", "op": "=", "value": "1"}},
	}, &page))
	if len(page.Items) != 1 || page.Items[0].Record != 1 || page.Items[0].Number != fcExampleOrder {
		t.Fatal("legacy record number did not resolve to the original trade number")
	}
	// Recreate a pre-upgrade batch and an independently created, published
	// page with the same number. The upgrade must not apply finance again.
	run(`UPDATE accounts SET member_no=member_no+999 WHERE id IN (SELECT account_id FROM fcboard_users);
 INSERT INTO fcboard_invites SELECT source,1,account_id,'AbcdEf11',canonical,true,'{}' FROM fcboard_invites;
 UPDATE articles SET ann_no=ann_no+100,guide_no=guide_no+100 WHERE id IN (SELECT article_id FROM fcboard_articles);
 INSERT INTO articles(id,kind,title,body,published,revision,updated,ann_no)
 VALUES('previous','notice','Previous','Text',true,1,1,8);
 UPDATE fcboard_import SET numbers_applied=false;`)
	var ledger int64
	must(t, f.db.QueryRow(ctx, "SELECT count(*) FROM money_ledger").Scan(&ledger))
	must(t, f.svc.Migrate(ctx))
	countFC(t, f, "SELECT count(*) FROM accounts a JOIN fcboard_users u ON u.account_id=a.id WHERE u.legacy_id=a.member_no", 3)
	countFC(t, f, "SELECT count(*) FROM fcboard_articles f JOIN articles a ON a.id=f.article_id WHERE coalesce(a.ann_no,a.guide_no)=f.legacy_id", 3)
	countFC(t, f, "SELECT count(*) FROM articles WHERE id='previous' AND NOT published AND ann_no<>8", 1)
	countFC(t, f, "SELECT count(*) FROM fcboard_invites", 1)
	countFC(t, f, "SELECT count(*) FROM fcboard_invites WHERE code='AbcdEf22'", 1)
	countFC(t, f, "SELECT count(*) FROM accounts_member_no_seq WHERE NOT is_called AND last_value=126", 1)
	run(`UPDATE accounts SET invite_code=DEFAULT WHERE member_no=123;
 UPDATE products SET config=config||'{"visible":false}' WHERE plan_id IN (SELECT plan_id FROM fcboard_plans)`)
	must(t, f.svc.Migrate(ctx))
	countFC(t, f, "SELECT count(*) FROM accounts WHERE member_no=123 AND invite_code<>'AbcdEf22'", 1)
	countFC(t, f, "SELECT count(*) FROM products JOIN fcboard_plans USING(plan_id) WHERE (config->>'visible')::boolean", 0)
	countFC(t, f, "SELECT count(*) FROM orders", 4)
	countFC(t, f, "SELECT count(*) FROM money_ledger", ledger)
	countFC(t, f, "SELECT count(*) FROM accounts WHERE member_no=123 AND commission=100 AND balance=1200", 1)
}

func TestFCBoardUnboundGroup(t *testing.T) {
	f := migrationFixture(t)
	x := fcRights(t)
	ctx := t.Context()
	_, err := f.svc.ImportFCBoard(ctx, &x, true)
	must(t, err)
	var data struct {
		Groups []struct {
			ID               string
			Number, Revision int64
		}
	}
	path := "/v1/admin/access-groups"
	must(t, f.admin.Do(ctx, "GET", path, nil, &data))
	if len(data.Groups) != 2 || data.Groups[1].Number != 8 {
		t.Fatal("expected original group numbers")
	}
	g := data.Groups[1]
	must(t, f.admin.Do(ctx, "POST", path, map[string]any{"id": g.ID, "revision": g.Revision, "name": "Group 8", "plans": []string{}, "lines": []string{}}, nil))
	countFC(t, f, "SELECT count(*) FROM access_groups WHERE number=8 AND name='Group 8'", 1)
	var result struct{ Total int64 }
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/members/search", map[string]any{
		"conditions": []map[string]string{{"field": "access_no", "op": "=", "value": "8"}},
	}, &result))
	countFC(t, f, "SELECT count(*) FROM account_access a JOIN access_groups g ON g.id=a.group_id WHERE g.number=8", result.Total)
}
